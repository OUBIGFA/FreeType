package mascot

import (
	"embed"
	"io/fs"
)

//go:embed web/* web/vendor/* web/audio/*
var webFiles embed.FS

// WebFS returns the embedded static assets served to the mascot WebView2 windows.
func WebFS() fs.FS {
	sub, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err)
	}
	return sub
}
