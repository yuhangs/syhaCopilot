package tool

import (
	"net/http"
	"sync"

	"github.com/tmc/langchaingo/tools"

	"github.com/syha/syha-app/internal/codeexec"
	"github.com/syha/syha-app/internal/dependency"
	"github.com/syha/syha-app/internal/email"
	"github.com/syha/syha-app/internal/filesys"
	"github.com/syha/syha-app/internal/models"
	"github.com/syha/syha-app/internal/skill"
)

// AgentStore is the interface that AgentManager satisfies for agent CRUD tools.
// Defined here to avoid circular import (tool ↔ agent).
type AgentStore interface {
	Create(agent *models.AgentDefinition) error
	List() []models.AgentSummary
}

// Registry manages the set of available tools and provides
// methods to convert them to langchaingo Tool interface.
type Registry struct {
	mu    sync.RWMutex
	tools map[string]tools.Tool
}

// NewRegistry creates an empty tool registry.
func NewRegistry() *Registry {
	return &Registry{
		tools: make(map[string]tools.Tool),
	}
}

// Register adds a tool to the registry.
func (r *Registry) Register(t tools.Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tools[t.Name()] = t
}

// Unregister removes a tool by name.
func (r *Registry) Unregister(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tools, name)
}

// Get returns a tool by name.
func (r *Registry) Get(name string) (tools.Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

// List returns all registered tool names.
func (r *Registry) List() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	return names
}

// ToLangchainTools converts all registered tools into a slice
// of langchaingo Tool suitable for agent creation.
func (r *Registry) ToLangchainTools() []tools.Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]tools.Tool, 0, len(r.tools))
	for _, t := range r.tools {
		out = append(out, t)
	}
	return out
}

// ToolOptions holds dependencies needed by built-in tools.
type ToolOptions struct {
	FileManager  *filesys.FileManager
	Executor     ShellExecutor
	CodeExecutor *codeexec.Executor
	Scheduler    interface{}
	DepManager   *dependency.Manager
	SkillManager *skill.Manager
	SkillsDir    string
	AgentStore   AgentStore
	HTTPClient   *http.Client   // optional: proxy-aware HTTP client for http_request tool
	EmailManager *email.Manager // optional: email manager for email tools
}

// ShellExecutor abstracts shell command execution.
type ShellExecutor interface {
	Execute(cmd string, args []string, workDir string, timeout int) (stdout string, stderr string, exitCode int, err error)
}

// RegisterBuiltinTools registers all built-in tools into the registry.
func RegisterBuiltinTools(registry *Registry, opts *ToolOptions) {
	registry.Register(NewFileReadTool(opts.FileManager))
	registry.Register(NewFileWriteTool(opts.FileManager))
	registry.Register(NewFileListTool(opts.FileManager))
	registry.Register(NewFileSearchTool(opts.FileManager))
	registry.Register(NewFileDeleteTool(opts.FileManager))
	registry.Register(NewShellExecTool(opts.Executor))
	// Use proxy-aware HTTP client if provided, otherwise default
	if opts.HTTPClient != nil {
		registry.Register(NewHTTPRequestToolWithClient(opts.HTTPClient))
	} else {
		registry.Register(NewHTTPRequestTool())
	}
	registry.Register(NewClipboardReadTool())
	registry.Register(NewClipboardWriteTool())
	registry.Register(NewProcessListTool())
	registry.Register(NewSystemInfoTool())
	registry.Register(NewCodeExecTool(opts.CodeExecutor))
	registry.Register(NewScheduleTaskTool(opts.Scheduler))
	if opts.DepManager != nil {
		registry.Register(NewDepInstallTool(opts.DepManager))
	}
	if opts.SkillManager != nil {
		registry.Register(NewSkillSaveTool(opts.SkillManager, opts.SkillsDir))
		registry.Register(NewSkillListTool(opts.SkillManager))
		if opts.CodeExecutor != nil {
			registry.Register(NewSkillRunTool(opts.SkillManager, opts.SkillsDir, opts.CodeExecutor))
		}
	}
	if opts.AgentStore != nil {
		registry.Register(NewAgentCreateTool(opts.AgentStore))
		registry.Register(NewAgentListTool(opts.AgentStore))
	}
	if opts.EmailManager != nil {
		registry.Register(NewEmailSearchTool(opts.EmailManager))
		registry.Register(NewEmailSendTool(opts.EmailManager))
		registry.Register(NewEmailGetMessageTool(opts.EmailManager, opts.FileManager))
		registry.Register(NewEmailGetAttachmentTool(opts.EmailManager, opts.FileManager))
		registry.Register(NewEmailGetAllAttachmentsTool(opts.EmailManager, opts.FileManager))
		registry.Register(NewEmailListFoldersTool(opts.EmailManager))
	}
	if opts.CodeExecutor != nil && opts.Executor != nil {
		registry.Register(NewFileParseTool(opts.FileManager, opts.CodeExecutor, opts.Executor))
	}
}
