package protocol

import "strings"

type SourceKind string

const (
	SourceImage    SourceKind = "image"
	SourceTemplate SourceKind = "template"
	SourceFork     SourceKind = "fork"
)

// Source is where a Sandbox came from; exactly one field is set.
type Source struct {
	Template string `json:"template,omitempty"`
	Image    string `json:"image,omitempty"`
	Fork     string `json:"fork,omitempty"`
}

func (s Source) Kind() SourceKind {
	kind, _ := s.origin()
	return kind
}

func (s Source) String() string {
	kind, ref := s.origin()
	if kind == "" {
		return ""
	}
	return string(kind) + ":" + ref
}

func ParseSource(s string) Source {
	kind, ref, _ := strings.Cut(s, ":")
	switch SourceKind(kind) {
	case SourceImage:
		return Source{Image: ref}
	case SourceTemplate:
		return Source{Template: ref}
	case SourceFork:
		return Source{Fork: ref}
	default:
		return Source{}
	}
}

func (s Source) origin() (SourceKind, string) {
	switch {
	case s.Fork != "":
		return SourceFork, s.Fork
	case s.Template != "":
		return SourceTemplate, s.Template
	case s.Image != "":
		return SourceImage, s.Image
	default:
		return "", ""
	}
}
