package builder

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kevindiu/kurokoAI/internal/config"
	appruntime "github.com/kevindiu/kurokoAI/internal/runtime"
)

func TestValidateGoAST_SecurityGuardrails(t *testing.T) {
	safeCode := `package main
import (
	"net/http"
	"github.com/kevindiu/kurokoAI/pkg/appkit"
)
func main() {
	_, _ = appkit.New(appkit.Config{})
	_ = http.StatusOK
}`
	if err := validateGoAST(safeCode); err != nil {
		t.Fatalf("expected safe code to pass AST check, got: %v", err)
	}

	unsafeCases := []struct {
		name string
		pkg  string
	}{
		{"os/exec", "os/exec"},
		{"syscall", "syscall"},
		{"unsafe", "unsafe"},
		{"plugin", "plugin"},
	}
	for _, tc := range unsafeCases {
		t.Run(tc.name, func(t *testing.T) {
			code := "package main\nimport _ \"" + tc.pkg + "\"\nfunc main(){}\n"
			if err := validateGoAST(code); err == nil {
				t.Fatalf("expected forbidden import %s to be rejected", tc.pkg)
			}
		})
	}
}

func TestExtractGoCode(t *testing.T) {
	raw := "Here is your app:\n```go\npackage main\nfunc main() {}\n```\nDone!"
	got := extractGoCode(raw)
	if !strings.HasPrefix(got, "package main") {
		t.Fatalf("unexpected extracted code: %q", got)
	}
}

// TestOfflineAppCompileAndUnixSocketBoot verifies the core kurokoAI pipeline end-to-end:
// generating a Go Topic App using pkg/appkit, compiling offline with GOPROXY=off,
// booting over a Unix Domain Socket, and serving HTTP + /_health + /_meta/state.
func TestOfflineAppCompileAndUnixSocketBoot(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	sockDir, err := os.MkdirTemp("/tmp", "kuroko-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockDir)

	cfg := &config.Config{
		Port:         "8080",
		DataDir:      tmpDir,
		SocketDir:    sockDir,
		RepoRoot:     repoRoot,
		GoBinary:     "go",
		OfflineBuild: true,
	}
	b := &Builder{cfg: cfg}

	srcDir := filepath.Join(tmpDir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := b.writeAppGoMod(srcDir); err != nil {
		t.Fatalf("writeAppGoMod: %v", err)
	}

	sampleApp := `package main

import (
	"context"
	"log"
	"net/http"

	"github.com/kevindiu/kurokoAI/pkg/appkit"
)

func main() {
	app, err := appkit.New(appkit.Config{
		Title: "Test Budget Tracker",
		Icon:  "💰",
		MetaState: func(ctx context.Context) (any, error) {
			return map[string]any{"items": 3, "total": 1250}, nil
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	app.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		app.RenderPage(w, "Test Budget Tracker", "<main><h1>Budget OK</h1></main>")
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
`
	if err := validateGoAST(sampleApp); err != nil {
		t.Fatalf("AST check failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(sampleApp), 0o644); err != nil {
		t.Fatal(err)
	}

	binPath := filepath.Join(tmpDir, "app.bin")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	out, err := b.compileApp(ctx, srcDir, binPath)
	if err != nil {
		t.Fatalf("offline compile failed: %v\noutput:\n%s", err, out)
	}

	// Boot compiled binary over Unix socket (without Postgres DSN) and verify /_health, /_meta/state, and /
	sockPath := filepath.Join(sockDir, "test-budget.sock")
	cmd := execCommandForTest(ctx, binPath, sockPath)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start binary: %v", err)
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

	if err := appruntime.WaitForSocketHealth(ctx, sockPath, done, 5*time.Second); err != nil {
		t.Fatalf("health check failed: %v", err)
	}

	client := appruntime.UnixHTTPClient(sockPath, 3*time.Second)
	resp, err := client.Get("http://unix/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /, got %d", resp.StatusCode)
	}

	metaResp, err := client.Get("http://unix/_meta/state")
	if err != nil {
		t.Fatalf("GET /_meta/state: %v", err)
	}
	defer metaResp.Body.Close()
	if metaResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /_meta/state, got %d", metaResp.StatusCode)
	}
}
