package appkit

import (
	"fmt"
	"html"
	"net/http"
)

// RenderPage renders a complete, responsive HTML5 document backed by local Datastar v1 and AppKit UI styles.
func (a *App) RenderPage(w http.ResponseWriter, title, bodyHTML string) {
	a.RenderPageWithHead(w, title, "", bodyHTML)
}

// RenderPageWithHead renders a full page allowing optional extra <head> elements (such as inline CSS).
func (a *App) RenderPageWithHead(w http.ResponseWriter, title, extraHead, bodyHTML string) {
	if title == "" {
		title = a.cfg.Title
	}
	baseHref := a.URL("/")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <base href="%s" />
  <title>%s</title>
  <link rel="stylesheet" href="/assets/appkit.css" />
  <script type="module" src="/assets/datastar.js"></script>
  %s
</head>
<body class="appkit-body">
  <div class="appkit-container">
    %s
  </div>
</body>
</html>`,
		html.EscapeString(baseHref),
		html.EscapeString(title),
		extraHead,
		bodyHTML,
	)
}
