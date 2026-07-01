// Package prompts provides embedded prompt templates loaded from markdown files.
// Prompts are organized as:
//   - *.md        — plain prompts (no variable substitution needed)
//   - *.template.md — template prompts with {{variable}} placeholders
//
// All files are embedded into the binary via Go's embed package and loaded at runtime.
package prompts

import (
	"embed"
	"fmt"
	"strings"
	"text/template"
)

//go:embed data/*
var promptFS embed.FS

// Load reads a plain prompt file (no template substitution).
// Example: Load("system_default.md")
func Load(name string) (string, error) {
	data, err := promptFS.ReadFile("data/" + name)
	if err != nil {
		return "", fmt.Errorf("prompts: load %q: %w", name, err)
	}
	return string(data), nil
}

// MustLoad is like Load but panics on error. Use for prompts that must exist at startup.
func MustLoad(name string) string {
	s, err := Load(name)
	if err != nil {
		panic(fmt.Sprintf("prompts: failed to load %q: %v", name, err))
	}
	return s
}

// MustRender is like Render but panics on error. Use for templates that must exist.
func MustRender(name string, vars map[string]string) string {
	s, err := Render(name, vars)
	if err != nil {
		panic(fmt.Sprintf("prompts: failed to render %q: %v", name, err))
	}
	return s
}

// Render loads a template file and renders it with the given variables.
// Variables are referenced as {{key}} in the template.
// Example:
//
//	Render("planner.template.md", map[string]string{
//	    "userInput":  "帮我查一下邮件",
//	    "toolNames":  "file_read, shell_exec",
//	})
func Render(name string, vars map[string]string) (string, error) {
	data, err := promptFS.ReadFile("data/" + name)
	if err != nil {
		return "", fmt.Errorf("prompts: render %q: %w", name, err)
	}

	// Use text/template for {{.key}} syntax, but our templates use {{key}}
	// without the dot, so we wrap them.
	wrapped := wrapTemplate(string(data))
	tmpl, err := template.New(name).Option("missingkey=error").Parse(wrapped)
	if err != nil {
		return "", fmt.Errorf("prompts: parse template %q: %w", name, err)
	}

	var sb strings.Builder
	if err := tmpl.Execute(&sb, vars); err != nil {
		return "", fmt.Errorf("prompts: execute template %q: %w", name, err)
	}
	return sb.String(), nil
}

// wrapTemplate converts {{key}} syntax to {{.key}} for Go's text/template.
// It also escapes literal {{ and }} that are not template variables.
func wrapTemplate(s string) string {
	// Replace {{varName}} with {{.varName}}
	// We use a simple regex-free approach: find {{ followed by identifier chars and }}
	var sb strings.Builder
	i := 0
	for i < len(s) {
		if i+1 < len(s) && s[i] == '{' && s[i+1] == '{' {
			// Found potential template variable
			close := strings.Index(s[i+2:], "}}")
			if close >= 0 {
				inner := s[i+2 : i+2+close]
				inner = strings.TrimSpace(inner)
				// Only treat as template var if it looks like an identifier
				if isValidTemplateVar(inner) {
					sb.WriteString("{{.")
					sb.WriteString(inner)
					sb.WriteString("}}")
					i += 4 + close // skip past {{var}}
					continue
				}
			}
		}
		sb.WriteByte(s[i])
		i++
	}
	return sb.String()
}

func isValidTemplateVar(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			continue
		}
		return false
	}
	return true
}

// RenderWithBool is like Render but uses interface{} values, supporting
// conditionals based on bool flags. Variables are still strings at their core.
func RenderWithBool(name string, vars map[string]interface{}) (string, error) {
	data, err := promptFS.ReadFile("data/" + name)
	if err != nil {
		return "", fmt.Errorf("prompts: render %q: %w", name, err)
	}

	wrapped := wrapTemplate(string(data))
	tmpl, err := template.New(name).Option("missingkey=zero").Parse(wrapped)
	if err != nil {
		return "", fmt.Errorf("prompts: parse template %q: %w", name, err)
	}

	var sb strings.Builder
	if err := tmpl.Execute(&sb, vars); err != nil {
		return "", fmt.Errorf("prompts: execute template %q: %w", name, err)
	}
	return sb.String(), nil
}

// List returns all embedded prompt filenames for debugging.
func List() []string {
	entries, err := promptFS.ReadDir("data")
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}
