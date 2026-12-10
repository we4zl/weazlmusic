package web

import "embed"

//go:embed *.html *.css *.js *.png *.webp practice
var Files embed.FS
