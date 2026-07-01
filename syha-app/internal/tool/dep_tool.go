package tool

import (
	"context"
	"fmt"
	"strings"

	"github.com/tmc/langchaingo/tools"

	"github.com/syha/syha-app/internal/dependency"
)

// DepInstallTool installs and tracks system dependencies (Python packages, Node packages, etc.).
// It ensures each component is installed only once by checking a persistent database.
type DepInstallTool struct {
	depManager *dependency.Manager
}

// NewDepInstallTool creates a dependency installation tool.
func NewDepInstallTool(depManager *dependency.Manager) *DepInstallTool {
	return &DepInstallTool{depManager: depManager}
}

func (t *DepInstallTool) Name() string { return "dep_install" }

func (t *DepInstallTool) Description() string {
	return `安装缺失的 Python 或 Node.js 包依赖。
输入格式："<类型>\n<包名>"
- 类型："python"（pip install）或 "node"（npm install）
- 包名：要安装的包（如 "python-pptx"、"openpyxl"、"Pillow"）

示例：
  "python\npython-pptx"  → 通过 pip 安装 python-pptx
  "python\nopenpyxl"     → 通过 pip 安装 openpyxl
  "node\naxios"          → 通过 npm 安装 axios

此工具会：
- 检查包是否已安装（数据库缓存 + 系统检查）
- 仅在尚未安装时执行安装
- 持久化记录安装状态，避免重复安装

在编写依赖第三方库的 Python 代码之前使用此工具。
用于替代高风险的 shell_exec("pip install ...") 调用，需要显式确认。`
}

func (t *DepInstallTool) Call(ctx context.Context, input string) (string, error) {
	if t.depManager == nil {
		return "", fmt.Errorf("dependency manager not initialized")
	}

	pkgType, pkgName := parseArg2(input)
	if pkgName == "" {
		return "", fmt.Errorf("input must be '<type>\\n<package_name>'")
	}

	pkgType = strings.TrimSpace(strings.ToLower(pkgType))
	pkgName = strings.TrimSpace(pkgName)

	if pkgName == "" {
		return "", fmt.Errorf("empty package name")
	}

	// Normalize type
	switch pkgType {
	case "python", "pip":
		pkgType = "python"
	case "node", "npm", "javascript":
		pkgType = "node"
	default:
		return "", fmt.Errorf("unsupported package type: '%s' (use 'python' or 'node')", pkgType)
	}

	alreadyInstalled, output, err := t.depManager.Ensure(pkgType, pkgName)
	if err != nil {
		return fmt.Sprintf("Installation failed: %v\n%s", err, output), nil
	}

	if alreadyInstalled {
		return output, nil
	}

	return fmt.Sprintf("Package '%s' installed successfully.\n%s", pkgName, output), nil
}

var _ tools.Tool = (*DepInstallTool)(nil)
