// Package web embeds the panel front-end assets into the single binary.
package web

import "embed"

//go:embed static/*
var Static embed.FS
