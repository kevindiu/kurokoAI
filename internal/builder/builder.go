package builder

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kevindiu/kurokoAI/internal/config"
	"github.com/kevindiu/kurokoAI/internal/db"
	"github.com/kevindiu/kurokoAI/internal/gitrepo"
	"github.com/kevindiu/kurokoAI/internal/llm"
	appruntime "github.com/kevindiu/kurokoAI/internal/runtime"
)

// BuildResult summarizes a completed Topic Web App build & deployment.
type BuildResult struct {
	Version   int    `json:"version"`
	URL       string `json:"url"`
	Changelog string `json:"changelog"`
	BuildLog  string `json:"build_log"`
}

// Builder is the App Builder Sub-Agent that generates, verifies (AST + go vet + go build + HTTP smoke test),
// and atomically activates Go + PostgreSQL + Datastar v1 Topic Web Apps inside the same container.
type Builder struct {
	cfg       *config.Config
	store     *db.Store
	llmRouter *llm.Router
	runtime   *appruntime.Manager
}

func New(cfg *config.Config, store *db.Store, llmRouter *llm.Router, rt *appruntime.Manager) *Builder {
	return &Builder{
		cfg:       cfg,
		store:     store,
		llmRouter: llmRouter,
		runtime:   rt,
	}
}

func (b *Builder) builderParams() config.BuilderParams {
	if b.llmRouter != nil {
		bp := b.llmRouter.Settings().Builder
		if bp.MaxBuildAttempts > 0 {
			return bp
		}
	}
	offline := true
	if b.cfg != nil {
		offline = b.cfg.OfflineBuild
	}
	return config.DefaultBuilderParams(offline)
}

// BuildApp generates (or evolves) a Topic's independent Go Web App, runs deterministic QA sensors
// with configurable self-healing retries, and exposes it live at /apps/{slug}/.
func (b *Builder) BuildApp(ctx context.Context, topic *db.Topic, spec, changelog string, onProgress func(stage, detail string)) (*BuildResult, error) {
	bp := b.builderParams()
	progress := func(stage, detail string) {
		if onProgress != nil {
			onProgress(stage, detail)
		}
	}

	progress("provisioning_db", fmt.Sprintf("Preparing isolated PostgreSQL database for /apps/%s/...", topic.Slug))
	_ = b.store.UpdateTopicAppState(ctx, topic.ID, "building", topic.AppVersion)

	creds, err := b.store.ProvisionTopicDB(ctx, topic)
	if err != nil {
		_ = b.store.UpdateTopicAppState(ctx, topic.ID, "error", topic.AppVersion)
		return nil, fmt.Errorf("provision topic database: %w", err)
	}

	nextVersion := topic.AppVersion + 1
	appRoot := b.runtime.AppDir(topic.Slug)
	releaseDir := filepath.Join(appRoot, "releases", fmt.Sprintf("v%d", nextVersion))
	srcDir := filepath.Join(releaseDir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		return nil, err
	}

	// Best-effort pre-upgrade pg_dump snapshot so rollback can optionally restore schema/data
	if bp.PreUpgradeDBSnapshot && topic.AppVersion > 0 {
		b.snapshotTopicDB(ctx, topic, filepath.Join(appRoot, "releases", fmt.Sprintf("v%d", topic.AppVersion), "db_backup.sql"))
	}

	// Read existing source & DB schema for evolutionary upgrades
	existingCode := ""
	if raw, err := os.ReadFile(b.runtime.CurrentSource(topic.Slug)); err == nil {
		existingCode = string(raw)
	}
	existingTables, _ := b.store.InspectTopicDB(ctx, creds.DBName)

	// Prepare offline-capable go.mod pointing to pre-cached kurokoAI module
	if err := b.writeAppGoMod(srcDir); err != nil {
		return nil, err
	}

	messages := []llm.Message{
		{
			Role:    "user",
			Content: buildUserPrompt(topic, spec, existingCode, existingTables),
		},
	}

	sysGuide := appBuilderSystemGuide
	if extra := strings.TrimSpace(bp.CustomBuilderInstructions); extra != "" {
		sysGuide += "\n\n### Custom Builder Instructions\n" + extra + "\n"
	}

	var buildLog strings.Builder
	maxAttempts := bp.MaxBuildAttempts
	if maxAttempts <= 0 {
		maxAttempts = 4
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		progress("generating_code", fmt.Sprintf("Writing Go + Datastar Web App (attempt %d/%d)...", attempt, maxAttempts))
		resp, err := b.llmRouter.Generate(ctx, llm.RoleBuilder, llm.Request{
			System:      sysGuide,
			Messages:    messages,
			MaxTokens:   bp.BuilderMaxTokens,
			Temperature: bp.BuilderTemperature,
		}, nil)
		if err != nil {
			_ = b.store.UpdateTopicAppState(ctx, topic.ID, "error", topic.AppVersion)
			return nil, fmt.Errorf("builder LLM error: %w", err)
		}

		goCode := extractGoCode(resp.Text)
		if goCode == "" {
			messages = append(messages,
				llm.Message{Role: "assistant", Content: resp.Text},
				llm.Message{Role: "user", Content: "Your response did not contain a valid Go `package main` file. Output ONLY the complete `main.go` source code inside a ```go code block."},
			)
			continue
		}

		// Sensor 1: Static Go AST security & syntax validation (configurable forbidden imports)
		if bp.ASTSecurityScan {
			progress("verifying_ast", "Running static Go AST security & syntax checks...")
			if astErr := validateGoASTWithPolicy(goCode, bp.ForbiddenImports); astErr != nil {
				buildLog.WriteString(fmt.Sprintf("[attempt %d AST error] %v\n", attempt, astErr))
				messages = append(messages,
					llm.Message{Role: "assistant", Content: "```go\n" + goCode + "\n```"},
					llm.Message{Role: "user", Content: fmt.Sprintf("Static AST check failed:\n%s\n\nFix the code and return the complete `main.go`.", astErr.Error())},
				)
				continue
			}
		}

		mainGoPath := filepath.Join(srcDir, "main.go")
		if err := os.WriteFile(mainGoPath, []byte(goCode), 0o644); err != nil {
			return nil, err
		}

		// Sensor 2: go vet + go build (offline via pre-cached GOPROXY=off when enabled)
		progress("compiling", fmt.Sprintf("Compiling Go binary (v%d)...", nextVersion))
		binPath := filepath.Join(releaseDir, "app.bin")
		compileOut, compileErr := b.compileApp(ctx, srcDir, binPath)
		if compileErr != nil {
			buildLog.WriteString(fmt.Sprintf("[attempt %d compile error]\n%s\n", attempt, compileOut))
			messages = append(messages,
				llm.Message{Role: "assistant", Content: "```go\n" + goCode + "\n```"},
				llm.Message{Role: "user", Content: fmt.Sprintf("Go compilation failed:\n%s\n\nFix all compiler/vet errors and output the complete corrected `main.go`.", compileOut)},
			)
			continue
		}

		// Sensor 3: Live Boot + HTTP Smoke Test over temp Unix socket
		progress("smoke_test", "Running live boot & HTTP smoke test against PostgreSQL...")
		smokeOut, smokeErr := b.smokeTestApp(ctx, topic, creds, binPath)
		if smokeErr != nil {
			buildLog.WriteString(fmt.Sprintf("[attempt %d smoke test error] %v\n%s\n", attempt, smokeErr, smokeOut))
			messages = append(messages,
				llm.Message{Role: "assistant", Content: "```go\n" + goCode + "\n```"},
				llm.Message{Role: "user", Content: fmt.Sprintf("The compiled app failed its live HTTP smoke test:\nError: %v\nLogs:\n%s\n\nFix the startup/SQL/handler bug and output the complete corrected `main.go`.", smokeErr, smokeOut)},
			)
			continue
		}

		// All sensors passed! Atomically swap `current` symlink -> releases/vN
		progress("activating", fmt.Sprintf("Launching /apps/%s/ (v%d)...", topic.Slug, nextVersion))
		if err := swapCurrentRelease(appRoot, fmt.Sprintf("releases/v%d", nextVersion)); err != nil {
			return nil, fmt.Errorf("swap current release: %w", err)
		}

		if changelog == "" {
			if nextVersion == 1 {
				changelog = "Initial app generated"
			} else {
				changelog = "Updated app features"
			}
		}

		// Commit verified release into the topic's embedded Git repository (branch -> ff merge -> tag vN)
		goModBytes, _ := os.ReadFile(filepath.Join(srcDir, "go.mod"))
		if hash, gitErr := gitrepo.CommitRelease(ctx, b.runtime.RepoDir(topic.Slug), nextVersion, changelog, map[string][]byte{
			"main.go": []byte(goCode),
			"go.mod":  goModBytes,
		}); gitErr != nil {
			slog.Warn("non-fatal git commit failed", "slug", topic.Slug, "err", gitErr)
		} else {
			buildLog.WriteString(fmt.Sprintf("Committed to embedded git repo (%s, tag v%d).\n", hash[:min(8, len(hash))], nextVersion))
		}

		buildLog.WriteString(fmt.Sprintf("v%d built and verified successfully on attempt %d.\n", nextVersion, attempt))

		_, _ = b.store.RecordAppVersion(ctx, topic.ID, nextVersion, changelog, buildLog.String(), "ready")
		_ = b.store.UpdateTopicAppState(ctx, topic.ID, "ready", nextVersion)
		topic.AppStatus = "ready"
		topic.AppVersion = nextVersion

		if err := b.runtime.Restart(ctx, topic); err != nil {
			slog.Warn("app verified but restart returned error", "slug", topic.Slug, "err", err)
		}

		return &BuildResult{
			Version:   nextVersion,
			URL:       "/apps/" + topic.Slug + "/",
			Changelog: changelog,
			BuildLog:  buildLog.String(),
		}, nil
	}

	_, _ = b.store.RecordAppVersion(ctx, topic.ID, nextVersion, changelog, buildLog.String(), "failed")
	status := "error"
	if topic.AppVersion > 0 {
		status = "ready" // keep previous working version active!
	}
	_ = b.store.UpdateTopicAppState(ctx, topic.ID, status, topic.AppVersion)
	return nil, fmt.Errorf("app build failed after %d attempts:\n%s", maxAttempts, buildLog.String())
}

// RollbackApp instantaneously switches a topic app back to a previous verified release version.
// If restoreDB is true and a pre-upgrade db_backup.sql snapshot exists for that version, it restores the topic's isolated PostgreSQL DB too.
func (b *Builder) RollbackApp(ctx context.Context, topic *db.Topic, version int, restoreDB bool) error {
	appRoot := b.runtime.AppDir(topic.Slug)
	relTarget := fmt.Sprintf("releases/v%d", version)
	if _, err := os.Stat(filepath.Join(appRoot, relTarget, "app.bin")); err != nil {
		return fmt.Errorf("release v%d not found: %w", version, err)
	}

	b.runtime.Stop(topic.Slug)

	if restoreDB && topic.AppDBName != "" {
		backupPath := filepath.Join(appRoot, relTarget, "db_backup.sql")
		if _, err := os.Stat(backupPath); err == nil {
			if err := b.restoreTopicDBSnapshot(ctx, topic, backupPath); err != nil {
				return fmt.Errorf("restore topic db snapshot: %w", err)
			}
		}
	}

	if err := swapCurrentRelease(appRoot, relTarget); err != nil {
		return err
	}
	if err := b.store.UpdateTopicAppState(ctx, topic.ID, "ready", version); err != nil {
		return err
	}
	topic.AppVersion = version
	topic.AppStatus = "ready"
	return b.runtime.Restart(ctx, topic)
}

// HasDBBackup reports whether a pre-upgrade SQL snapshot exists for a given release version.
func (b *Builder) HasDBBackup(slug string, version int) bool {
	p := filepath.Join(b.runtime.AppDir(slug), "releases", fmt.Sprintf("v%d", version), "db_backup.sql")
	_, err := os.Stat(p)
	return err == nil
}

func (b *Builder) restoreTopicDBSnapshot(ctx context.Context, topic *db.Topic, backupPath string) error {
	psql, err := exec.LookPath("psql")
	if err != nil {
		return fmt.Errorf("psql not installed in container; cannot restore SQL snapshot")
	}
	dsn, err := b.store.AdminDSNForTopic(topic.AppDBName)
	if err != nil {
		return err
	}
	resCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// Reset public schema cleanly before replaying the pg_dump snapshot
	resetCmd := exec.CommandContext(resCtx, psql, dsn, "-v", "ON_ERROR_STOP=1", "-c", "DROP SCHEMA IF EXISTS public CASCADE; CREATE SCHEMA public;")
	if out, err := resetCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("reset schema: %w (%s)", err, string(out))
	}
	restoreCmd := exec.CommandContext(resCtx, psql, dsn, "-v", "ON_ERROR_STOP=1", "-f", backupPath)
	if out, err := restoreCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("replay backup: %w (%s)", err, string(out))
	}
	return nil
}

// ReadCurrentSource returns the active main.go source code for a topic app (used in Developer Mode).
func (b *Builder) ReadCurrentSource(slug string) (string, error) {
	raw, err := os.ReadFile(b.runtime.CurrentSource(slug))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// BuildFromSource verifies (AST -> go vet -> offline go build -> live smoke test) user-edited Go code
// directly from the Developer Mode Code IDE, deploying either to Staging Preview (/apps/{slug}~preview/)
// or directly to Production (/apps/{slug}/).
func (b *Builder) BuildFromSource(ctx context.Context, topic *db.Topic, goCode, changelog string, previewOnly bool) (*BuildResult, error) {
	if err := validateGoAST(goCode); err != nil {
		return nil, err
	}
	creds, err := b.store.ProvisionTopicDB(ctx, topic)
	if err != nil {
		return nil, fmt.Errorf("provision topic database: %w", err)
	}

	appRoot := b.runtime.AppDir(topic.Slug)
	nextVersion := topic.AppVersion + 1

	var targetDir string
	if previewOnly {
		b.runtime.StopPreview(topic.Slug)
		targetDir = b.runtime.PreviewDir(topic.Slug)
		_ = os.RemoveAll(targetDir)
	} else {
		if topic.AppVersion > 0 {
			b.snapshotTopicDB(ctx, topic, filepath.Join(appRoot, "releases", fmt.Sprintf("v%d", topic.AppVersion), "db_backup.sql"))
		}
		targetDir = filepath.Join(appRoot, "releases", fmt.Sprintf("v%d", nextVersion))
	}

	srcDir := filepath.Join(targetDir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		return nil, err
	}
	if err := b.writeAppGoMod(srcDir); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(goCode), 0o644); err != nil {
		return nil, err
	}

	binPath := filepath.Join(targetDir, "app.bin")
	if out, err := b.compileApp(ctx, srcDir, binPath); err != nil {
		return nil, fmt.Errorf("%w\n%s", err, out)
	}
	if out, err := b.smokeTestApp(ctx, topic, creds, binPath); err != nil {
		return nil, fmt.Errorf("smoke test failed: %w\n%s", err, out)
	}

	if previewOnly {
		if _, err := b.runtime.EnsurePreviewRunning(ctx, topic); err != nil {
			return nil, err
		}
		return &BuildResult{
			Version:   topic.AppVersion,
			URL:       "/apps/" + topic.Slug + "~preview/",
			Changelog: "Preview deployment ready",
		}, nil
	}

	if err := swapCurrentRelease(appRoot, fmt.Sprintf("releases/v%d", nextVersion)); err != nil {
		return nil, err
	}
	if changelog == "" {
		changelog = "Manual edit from Code IDE"
	}
	goModBytes, _ := os.ReadFile(filepath.Join(srcDir, "go.mod"))
	_, _ = gitrepo.CommitRelease(ctx, b.runtime.RepoDir(topic.Slug), nextVersion, changelog, map[string][]byte{
		"main.go": []byte(goCode),
		"go.mod":  goModBytes,
	})
	_, _ = b.store.RecordAppVersion(ctx, topic.ID, nextVersion, changelog, "Verified & deployed from Code IDE", "ready")
	_ = b.store.UpdateTopicAppState(ctx, topic.ID, "ready", nextVersion)
	topic.AppStatus = "ready"
	topic.AppVersion = nextVersion
	_ = b.runtime.Restart(ctx, topic)

	return &BuildResult{
		Version:   nextVersion,
		URL:       "/apps/" + topic.Slug + "/",
		Changelog: changelog,
	}, nil
}

// PromotePreview promotes a verified staging preview (/apps/{slug}~preview/) to live production (/apps/{slug}/).
func (b *Builder) PromotePreview(ctx context.Context, topic *db.Topic, changelog string) (*BuildResult, error) {
	previewSrc := filepath.Join(b.runtime.PreviewDir(topic.Slug), "src", "main.go")
	raw, err := os.ReadFile(previewSrc)
	if err != nil {
		return nil, fmt.Errorf("no preview deployment found to promote: %w", err)
	}
	if changelog == "" {
		changelog = "Promoted from preview deployment"
	}
	res, err := b.BuildFromSource(ctx, topic, string(raw), changelog, false)
	if err != nil {
		return nil, err
	}
	b.DiscardPreview(topic.Slug)
	return res, nil
}

// DiscardPreview stops and deletes a topic's staging preview deployment.
func (b *Builder) DiscardPreview(slug string) {
	b.runtime.StopPreview(slug)
	_ = os.RemoveAll(b.runtime.PreviewDir(slug))
}

func (b *Builder) writeAppGoMod(srcDir string) error {
	parentGoMod, err := os.ReadFile(filepath.Join(b.cfg.RepoRoot, "go.mod"))
	if err != nil {
		return fmt.Errorf("read parent go.mod: %w", err)
	}
	// Inherit the parent repo's exact require graph so offline builds (GOPROXY=off) never need network lookups
	content := strings.Replace(
		string(parentGoMod),
		"module github.com/kevindiu/kurokoAI",
		"module topicapp",
		1,
	)
	content += fmt.Sprintf("\nrequire github.com/kevindiu/kurokoAI v0.0.0\nreplace github.com/kevindiu/kurokoAI => %s\n", b.cfg.RepoRoot)

	if err := os.WriteFile(filepath.Join(srcDir, "go.mod"), []byte(content), 0o644); err != nil {
		return err
	}
	// Copy go.sum from parent repo so offline go build verifies checksums without touching network
	if sumBytes, err := os.ReadFile(filepath.Join(b.cfg.RepoRoot, "go.sum")); err == nil {
		_ = os.WriteFile(filepath.Join(srcDir, "go.sum"), sumBytes, 0o644)
	}
	return nil
}

func (b *Builder) compileApp(ctx context.Context, srcDir, binPath string) (string, error) {
	bp := b.builderParams()
	timeoutSec := bp.CompileTimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 45
	}
	buildCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	env := os.Environ()
	if bp.OfflineBuild {
		env = append(env, "GOPROXY=off")
	}

	// Step 1: go vet
	vetCmd := exec.CommandContext(buildCtx, b.cfg.GoBinary, "vet", "-mod=mod", ".")
	vetCmd.Dir = srcDir
	vetCmd.Env = env
	if out, err := vetCmd.CombinedOutput(); err != nil {
		return string(out), fmt.Errorf("go vet failed: %w", err)
	}

	// Step 2: go build
	buildCmd := exec.CommandContext(buildCtx, b.cfg.GoBinary, "build", "-mod=mod", "-trimpath", "-o", binPath, ".")
	buildCmd.Dir = srcDir
	buildCmd.Env = env
	out, err := buildCmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("go build failed: %w", err)
	}
	return string(out), nil
}

func (b *Builder) smokeTestApp(ctx context.Context, topic *db.Topic, creds *db.TopicDBCredentials, binPath string) (string, error) {
	sockPath := filepath.Join(b.cfg.SocketDir, topic.Slug+"-verify.sock")
	_ = os.Remove(sockPath)
	defer os.Remove(sockPath)

	var logBuf bytes.Buffer
	cmd := exec.CommandContext(ctx, binPath)
	cmd.Dir = filepath.Dir(binPath)
	cmd.Stdout = &logBuf
	cmd.Stderr = &logBuf
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"APP_SOCKET=" + sockPath,
		"APP_BASE_PATH=/apps/" + topic.Slug,
		"APP_DATABASE_URL=" + creds.DSN,
		"APP_TOKEN=verify",
		"APP_SLUG=" + topic.Slug,
		"HARNESS_INTERNAL_URL=http://127.0.0.1:" + b.cfg.Port,
	}

	if err := cmd.Start(); err != nil {
		return logBuf.String(), fmt.Errorf("start binary: %w", err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	defer func() {
		_ = cmd.Process.Kill()
		<-done
	}()

	smokeSec := b.builderParams().SmokeTestTimeoutSec
	if smokeSec <= 0 {
		smokeSec = 5
	}
	if err := appruntime.WaitForSocketHealth(ctx, sockPath, done, time.Duration(smokeSec)*time.Second); err != nil {
		return logBuf.String(), err
	}

	client := appruntime.UnixHTTPClient(sockPath, 4*time.Second)
	resp, err := client.Get("http://unix/")
	if err != nil {
		return logBuf.String(), fmt.Errorf("GET /: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	if resp.StatusCode != http.StatusOK {
		return logBuf.String() + "\nHTTP body:\n" + string(body), fmt.Errorf("GET / returned status %d", resp.StatusCode)
	}
	if strings.Contains(string(body), "Oops — something hit a snag") {
		return logBuf.String(), errors.New("GET / triggered panic recovery")
	}
	return logBuf.String(), nil
}

func (b *Builder) snapshotTopicDB(ctx context.Context, topic *db.Topic, outPath string) {
	if topic.AppDBName == "" {
		return
	}
	pgDump, err := exec.LookPath("pg_dump")
	if err != nil {
		return
	}
	dsn, err := b.store.AdminDSNForTopic(topic.AppDBName)
	if err != nil {
		return
	}
	dumpCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(dumpCtx, pgDump, "--no-owner", "--no-privileges", "-f", outPath, dsn)
	_ = cmd.Run()
}

// validateGoAST parses generated Go source code using default security import guardrails.
func validateGoAST(code string) error {
	return validateGoASTWithPolicy(code, config.DefaultBuilderParams(true).ForbiddenImports)
}

// validateGoASTWithPolicy parses generated Go source code and blocks any configured forbidden imports.
func validateGoASTWithPolicy(code string, forbiddenList []string) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", code, parser.ImportsOnly)
	if err != nil {
		return fmt.Errorf("Go syntax error: %w", err)
	}
	if file.Name.Name != "main" {
		return fmt.Errorf("expected `package main`, got `package %s`", file.Name.Name)
	}

	forbidden := make(map[string]bool, len(forbiddenList))
	for _, pkg := range forbiddenList {
		if trimmed := strings.TrimSpace(pkg); trimmed != "" {
			forbidden[trimmed] = true
		}
	}
	for _, imp := range file.Imports {
		pkg := strings.Trim(imp.Path.Value, `"`)
		if forbidden[pkg] {
			return fmt.Errorf("forbidden import %q: blocked by builder AST security policy", pkg)
		}
	}
	return nil
}

func swapCurrentRelease(appRoot, relTarget string) error {
	tmpLink := filepath.Join(appRoot, ".current.tmp")
	finalLink := filepath.Join(appRoot, "current")
	_ = os.Remove(tmpLink)
	if err := os.Symlink(relTarget, tmpLink); err != nil {
		return err
	}
	return os.Rename(tmpLink, finalLink)
}

func extractGoCode(text string) string {
	text = strings.TrimSpace(text)
	for _, fence := range []string{"```go", "```golang", "```"} {
		if idx := strings.Index(text, fence); idx >= 0 {
			rest := text[idx+len(fence):]
			if end := strings.Index(rest, "```"); end >= 0 {
				candidate := strings.TrimSpace(rest[:end])
				if strings.Contains(candidate, "package main") {
					return candidate
				}
			}
		}
	}
	if strings.Contains(text, "package main") {
		return text
	}
	return ""
}

func buildUserPrompt(topic *db.Topic, spec, existingCode string, tables []db.TableSchema) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Topic Title: %s\n", topic.Title))
	sb.WriteString(fmt.Sprintf("Topic Icon: %s\n", topic.Icon))
	sb.WriteString(fmt.Sprintf("Topic Slug (sub-path): /apps/%s/\n", topic.Slug))
	sb.WriteString(fmt.Sprintf("Topic Summary: %s\n\n", topic.Summary))

	if len(tables) > 0 {
		sb.WriteString("Existing PostgreSQL tables in this topic's isolated database (PRESERVE ALL EXISTING DATA — use additive migrations only!):\n")
		for _, t := range tables {
			var cols []string
			for _, c := range t.Columns {
				cols = append(cols, c.Name+" "+c.DataType)
			}
			sb.WriteString(fmt.Sprintf("- %s.%s (%d rows): %s\n", t.Schema, t.Table, t.RowCount, strings.Join(cols, ", ")))
		}
		sb.WriteString("\n")
	}

	if existingCode != "" {
		sb.WriteString("Existing `main.go` (evolve this cleanly while keeping existing features working):\n```go\n")
		sb.WriteString(existingCode)
		sb.WriteString("\n```\n\n")
	}

	sb.WriteString("User Requirements / Specification:\n")
	sb.WriteString(spec)
	sb.WriteString("\n\nOutput ONLY the complete, runnable `main.go` inside a single ```go code block.")
	return sb.String()
}

const appBuilderSystemGuide = `You are the kurokoAI Go Web App Builder Sub-Agent.
You write single-file, production-grade Go web apps (package main) that solve a real everyday user's problem with a clean, delightful UI.

### STRICT TECHNICAL CONTRACT (2026)
1. **Allowed Imports ONLY**: Go standard library (EXCEPT forbidden: os/exec, syscall, unsafe, plugin) plus:
   - "github.com/kevindiu/kurokoAI/pkg/appkit"
   - "github.com/jackc/pgx/v5"
   - "github.com/jackc/pgx/v5/pgxpool"
   - "github.com/google/uuid"
   - "github.com/pgvector/pgvector-go"
   DO NOT import any other third-party package (builds run offline with GOPROXY=off).

2. **App Initialization & Lifecycle**:
   - Initialize via: app, err := appkit.New(appkit.Config{Title: ..., Icon: ..., MetaState: func(ctx context.Context) (any, error) { ... }})
   - Always check app.PG() != nil and run idempotent PostgreSQL migrations at startup (CREATE SCHEMA IF NOT EXISTS ...; CREATE TABLE IF NOT EXISTS ...; ALTER TABLE ... ADD COLUMN IF NOT EXISTS ...;).
   - You have a dedicated PostgreSQL 18 database! Use proper relational tables, JSONB, full-text search, or custom schemas as fits the user's need.
   - Start with if err := app.Run(); err != nil { log.Fatal(err) } — never call http.ListenAndServe directly!

3. **Sub-Path Routing (/apps/{slug}/)**:
   - Register routes on app.HandleFunc("GET /", ...), app.HandleFunc("POST /items", ...), etc. (Standard Go 1.22+ ServeMux patterns; the reverse proxy strips /apps/{slug} automatically).
   - **CRITICAL**: For EVERY URL in HTML (href, action, Datastar @get/@post/@delete), ALWAYS use app.URL("/path") (for example: data-on:click="@post('" + app.URL("/items") + "')" or passing BasePath into html/template)!

4. **Frontend UI (Datastar v1 + AppKit CSS — Zero Node.js)**:
   - Render full pages with app.RenderPage(w, title, bodyHTML) (which automatically loads /assets/datastar.js and /assets/appkit.css).
   - Use **Datastar v1 syntax**:
     - Signals: data-signals="{title: '', amount: ''}"
     - Two-way binding: data-bind:title
     - Event triggers: data-on:click="@post('/apps/.../items')" or data-on:submit__prevent="@post('/apps/.../items')"
     - Backend reads signals via: var sig struct{ ... }; appkit.ReadSignals(r, &sig) (OR standard HTML form POST + redirect/SSE).
     - Backend responds with Datastar SSE via:
       sse, err := app.SSE(w, r)
       sse.PatchElements("#list", "outer", renderedFragmentHTML)
       sse.PatchSignals(map[string]any{"title": ""})
   - Always include an id="..." on every container that Datastar patches so morphing works cleanly!
   - Always call app.EmitStateChange(r.Context(), "short human summary", payload) after mutations so the Chat Agent stays synchronized.
   - Use clean AppKit CSS classes: .appkit-header, .appkit-grid, .appkit-stats, .appkit-stat, .appkit-card, .appkit-form, .appkit-row, .appkit-input, .appkit-select, .appkit-btn, .appkit-btn-primary, .appkit-btn-ghost, .appkit-btn-danger, .appkit-badge, .appkit-table, .appkit-empty.
   - Use html/template (or html.EscapeString) for ALL user-supplied data to prevent XSS.
   - Make the UI warm, spacious, intuitive for non-technical users, and match the user's language (e.g. Traditional Chinese / Cantonese if they wrote in Chinese, English if English).

5. **MetaState & Zero-Refresh Live Sync (PostgreSQL LISTEN/NOTIFY)**:
   - Always provide a meaningful MetaState function in appkit.Config that queries Postgres and returns a concise JSON summary (counts, totals, recent items) so the Chat Agent always knows the current state of the app!
   - For real-time zero-refresh sync when the Chat Agent updates data, expose GET /events using app.SSE(w, r) + app.ListenNotify(r.Context(), "app_updated", func(_ string) { sse.PatchElements("#app-content", "outer", renderContent(r.Context())) }), and attach data-init="@get('/apps/.../events')" on the main #app-content container so open browser tabs update live without F5!

6. **Platform Superpowers Available to Every Topic App**:
   - **Offline Interactive Charts**: Load <script src="/assets/chart.umd.min.js"></script> (Chart.js v4, bundled locally) via app.RenderPageWithHead(...) whenever visualizing budgets, trends, analytics, or progress!
   - **Built-In AI Helper**: Call text, err := app.AskAI(r.Context(), "system prompt", "user prompt") whenever an app feature benefits from in-app AI (e.g., auto-categorizing an expense, summarizing notes, generating suggestions) — zero API keys needed!
   - **Proactive Push Alerts**: Call app.Notify(r.Context(), "Alert Title", "Message") to send proactive notifications to the user's Telegram / Discord / Slack / ntfy channels!
   - **Per-Topic Blob / Object Storage**: Store uploaded images, receipts, or PDFs via meta, err := app.PutBlob(filename, mimeType, data) and serve them directly at app.BlobURL(meta.ID) (/_blobs/{id} is auto-registered!).
   - **Cross-Topic Event Bus**: Emit events via app.PublishEvent(r.Context(), "expense.added", payload) so other subscribed Topic Apps automatically react!
   - **Topic Secrets**: Read user-configured external API keys via app.Secret("MY_API_KEY").
   - **Cron / Webhook Hooks**: When building apps that support scheduled tasks or external webhooks (e.g. iOS Shortcuts), expose clean POST /_cron or POST /_webhook routes that accept JSON and emit NOTIFY app_updated.
`
