package mascot

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed web/* web/vendor/* web/audio/*
var webFiles embed.FS

//go:embed web/preview.html
var previewDocument string

func PreviewHTML(background string) string {
	return strings.ReplaceAll(previewDocument, "{{background}}", NormalizeHexColor(background, "#f2f2f4"))
}

// WebFS returns the embedded static assets served to the mascot WebView2 windows.
func WebFS() fs.FS {
	sub, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err)
	}
	return sub
}
