// Package tmux embeds the static tmux build context.
package tmux

import "embed"

//go:embed Dockerfile
var Context embed.FS
