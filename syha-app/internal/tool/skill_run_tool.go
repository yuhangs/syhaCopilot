package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tmc/langchaingo/tools"

	"github.com/syha/syha-app/internal/codeexec"
	"github.com/syha/syha-app/internal/logging"
	"github.com/syha/syha-app/internal/models"
	"github.com/syha/syha-app/internal/skill"
)

// SkillRunTool allows the agent to execute a saved skill's code.
// This is the "execution" side of the skill lifecycle — complementing skill_save.
type SkillRunTool struct {
	skillMgr   *skill.Manager
	skillsDir  string
	codeExec   *codeexec.Executor
}

// skillRunInput is the structured input for skill_run.
type skillRunInput struct {
	SkillID   string `json:"skill_id"`
	SkillName string `json:"skill_name"`
	Input     string `json:"input"` // input data for the skill (passed as stdin/args)
}

func NewSkillRunTool(skillMgr *skill.Manager, skillsDir string, codeExec *codeexec.Executor) *SkillRunTool {
	return &SkillRunTool{
		skillMgr:  skillMgr,
		skillsDir: skillsDir,
		codeExec:  codeExec,
	}
}

func (t *SkillRunTool) Name() string { return "skill_run" }

func (t *SkillRunTool) Description() string {
	return `执行 syha 技能库中已保存的技能。
当你需要实际运行一个之前已保存（通过 skill_save）或用户创建的技能时使用此工具。

输入必须是一个 JSON 对象，包裹在 {"input":"..."} 中：
{
  "skill_id": "可选——技能的 UUID",
  "skill_name": "可选——技能名称（skill_id 的替代方案）",
  "input": "可选——传递给技能的输入数据"
}

技能的代码文件（skill.py）将被执行并返回输出。
⚠️ 重要：先用 skill_list 查看有哪些可用技能，然后用 skill_run 执行你需要的那个。`
}

func (t *SkillRunTool) Call(ctx context.Context, input string) (string, error) {
	raw := parseArg1(input)
	var inp skillRunInput
	if err := json.Unmarshal([]byte(raw), &inp); err != nil {
		return "", fmt.Errorf("invalid JSON input for skill_run: %w", err)
	}

	// Find the skill
	var sk *models.Skill
	var err error

	if inp.SkillID != "" {
		sk, err = t.skillMgr.Get(inp.SkillID)
	} else if inp.SkillName != "" {
		sk, err = t.skillMgr.FindByName(inp.SkillName)
	} else {
		return "", fmt.Errorf("either skill_id or skill_name is required")
	}

	if err != nil {
		return "", fmt.Errorf("skill not found: %w", err)
	}

	// Check if code file exists
	codePath := filepath.Join(t.skillsDir, sk.ID, "skill.py")
	codeData, err := os.ReadFile(codePath)
	if err != nil {
		return "", fmt.Errorf("skill '%s' has no executable code (skill.py not found): %w", sk.Name, err)
	}

	code := string(codeData)

	// If there's input data, inject it into the code
	if inp.Input != "" {
		code = strings.Replace(code, "SKILL_INPUT_PLACEHOLDER", inp.Input, 1)
	}

	logging.L().Info("skill_run",
		"skill_id", sk.ID,
		"skill_name", sk.Name,
		"code_len", len(code),
		"has_input", inp.Input != "",
	)

	// Execute via code executor
	stdout, stderr, exitCode, execErr := t.codeExec.Execute("python", code, 120)
	if execErr != nil {
		return "", fmt.Errorf("skill execution error: %w\nstderr: %s", execErr, stderr)
	}
	if exitCode != 0 {
		return "", fmt.Errorf("skill exited with code %d\nstderr: %s\nstdout: %s", exitCode, stderr, stdout)
	}

	result := stdout
	if result == "" {
		result = "(skill executed successfully, no output)"
	}
	return result, nil
}

var _ tools.Tool = (*SkillRunTool)(nil)
