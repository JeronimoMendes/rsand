// Package base embeds the Base Image's build context.
package base

import "embed"

//go:embed Dockerfile daemon.json ghostty.terminfo
var Context embed.FS
