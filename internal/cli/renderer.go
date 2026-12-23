package cli

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"rule-router/cmd/rule-cli/templates"
)

// Renderer handles the logic for listing, showing, and rendering rule templates.
type Renderer struct {
	templateFS fs.FS
}

// NewRenderer creates a new template renderer.
func NewRenderer() *Renderer {
	return &Renderer{
		templateFS: templates.TemplateFS,
	}
}

// ListTemplates returns a list of available template names.
func (r *Renderer) ListTemplates() ([]string, error) {
	var templateNames []string
	err := fs.WalkDir(r.templateFS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// The path from WalkDir is already relative to the embed root.
		// No need to trim any "templates/" prefix.
		if !d.IsDir() && (strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml")) {
			name := strings.TrimSuffix(path, filepath.Ext(path))
			templateNames = append(templateNames, name)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to walk embedded templates: %w", err)
	}
	return templateNames, nil
}

// TemplateContent returns the raw content of a specific template.
func (r *Renderer) TemplateContent(templateName string) (string, error) {
	// The path inside the embed.FS does not include the "templates/" directory.
	// The embed root *is* the templates directory.
	filePath := fmt.Sprintf("%s.yaml", templateName)
	content, err := fs.ReadFile(r.templateFS, filePath)
	if err != nil {
		// Try .yml as a fallback
		filePath = fmt.Sprintf("%s.yml", templateName)
		content, err = fs.ReadFile(r.templateFS, filePath)
		if err != nil {
			return "", fmt.Errorf("template %q not found", templateName)
		}
	}
	return string(content), nil
}
