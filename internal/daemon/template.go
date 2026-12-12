package daemon

import (
	"context"
	"encoding/json"

	"github.com/JeronimoMendes/rsand/protocol"
)

// TemplateBackend is the optional Backend extension for shared Templates.
// Such Backends honor SandboxSpec.Template in CreateSandbox.
type TemplateBackend interface {
	SaveSandbox(ctx context.Context, owner, name, template string, replace bool) (protocol.Template, error)
	ListTemplates(ctx context.Context) ([]protocol.Template, error)
	DeleteTemplate(ctx context.Context, owner, name string) error
}

func (d *Daemon) templates() (TemplateBackend, error) {
	b, ok := d.backend.(TemplateBackend)
	if !ok {
		return nil, protocol.NewError(protocol.ErrUnsupported, "this Server doesn't support templates")
	}
	return b, nil
}

func checkTemplateName(name string) error {
	if !validName.MatchString(name) {
		return &protocol.Error{Code: protocol.CodeInvalidParams, Message: "a Template name is 1–63 lowercase letters, digits and dashes"}
	}
	return nil
}

func (d *Daemon) templateCall(ctx context.Context, owner, method string, params json.RawMessage) (any, error) {
	b, err := d.templates()
	if err != nil {
		return nil, err
	}
	switch method {
	case protocol.MethodSandboxSave:
		var p protocol.SandboxSaveParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		if !validName.MatchString(p.Name) {
			return nil, &protocol.Error{Code: protocol.CodeInvalidParams, Message: "a Sandbox name is lowercase letters, digits and dashes"}
		}
		if err := checkTemplateName(p.Template); err != nil {
			return nil, err
		}
		return b.SaveSandbox(ctx, owner, p.Name, p.Template, p.Replace)
	case protocol.MethodTemplateDelete:
		var p protocol.TemplateRef
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		if err := checkTemplateName(p.Name); err != nil {
			return nil, err
		}
		return struct{}{}, b.DeleteTemplate(ctx, owner, p.Name)
	default: // template.list
		templates, err := b.ListTemplates(ctx)
		if templates == nil {
			templates = []protocol.Template{}
		}
		return protocol.TemplateListResult{Templates: templates}, err
	}
}
