// Package web holds the iPhone app's static files, built into the binary.
package web

import "embed"

// Files is the app shell: HTML, CSS, scripts, manifest, service worker and icons.
//
//go:embed index.html style.css app.js api.js manifest.webmanifest sw.js icons/*.png
var Files embed.FS
