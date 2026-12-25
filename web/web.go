// Package web embeds the compiled administration interface.
package web

import "embed"

//go:embed all:dist
var Assets embed.FS
