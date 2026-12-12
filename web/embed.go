package web

import "embed"

// DistFS embeds the compiled React 19 + Tailwind v4 + shadcn/ui Main Shell.
//
//go:embed all:dist
var DistFS embed.FS

// AssetsFS embeds shared offline assets (Datastar v1 + AppKit UI CSS) served at /assets/*
// for every generated Go Topic Web App.
//
//go:embed all:assets
var AssetsFS embed.FS
