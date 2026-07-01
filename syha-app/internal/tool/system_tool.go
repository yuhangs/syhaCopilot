package tool

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/mem"
	"github.com/shirou/gopsutil/v3/process"
	"github.com/tmc/langchaingo/tools"
)

// ---- Process List Tool ----

type ProcessListTool struct{}

func NewProcessListTool() *ProcessListTool { return &ProcessListTool{} }

func (t *ProcessListTool) Name() string { return "process_list" }

func (t *ProcessListTool) Description() string {
	return `列出系统正在运行的进程。
输入：可选的进程名称过滤器（留空则列出全部）。
输出：进程列表，包含 PID、名称、CPU 占用率和内存使用量。
用于检查系统进程状态。`
}

func (t *ProcessListTool) Call(ctx context.Context, input string) (string, error) {
	procs, err := process.Processes()
	if err != nil {
		return "", fmt.Errorf("list processes: %w", err)
	}
	filter := strings.ToLower(parseArg1(input))
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Running processes (total: %d):\n", len(procs)))
	count := 0
	for _, p := range procs {
		name, err := p.Name()
		if err != nil {
			continue
		}
		if filter != "" && !strings.Contains(strings.ToLower(name), filter) {
			continue
		}
		cpuPercent, _ := p.CPUPercent()
		memPercent, _ := p.MemoryPercent()
		b.WriteString(fmt.Sprintf("  PID: %d  CPU: %.1f%%  MEM: %.1f%%  Name: %s\n",
			p.Pid, cpuPercent, memPercent, name))
		count++
		if count >= 100 {
			b.WriteString("  ... (truncated, showing first 100 matches)\n")
			break
		}
	}
	if count == 0 {
		return "No matching processes found.", nil
	}
	return b.String(), nil
}

var _ tools.Tool = (*ProcessListTool)(nil)

// ---- System Info Tool ----

type SystemInfoTool struct{}

func NewSystemInfoTool() *SystemInfoTool { return &SystemInfoTool{} }

func (t *SystemInfoTool) Name() string { return "system_info" }

func (t *SystemInfoTool) Description() string {
	return `获取系统信息，包括 CPU、内存、磁盘使用情况。
输入："cpu"、"memory"、"disk" 或 "all"（默认，全部显示）。
输出：系统资源使用统计。
用于检查系统健康状态和资源可用性。`
}

func (t *SystemInfoTool) Call(ctx context.Context, input string) (string, error) {
	category := strings.ToLower(parseArg1(input))
	if category == "" {
		category = "all"
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("System Info (%s/%s):\n", runtime.GOOS, runtime.GOARCH))
	b.WriteString(fmt.Sprintf("  CPUs: %d\n", runtime.NumCPU()))

	if category == "all" || category == "cpu" {
		percents, err := cpu.Percent(time.Second, false)
		if err == nil && len(percents) > 0 {
			b.WriteString(fmt.Sprintf("  CPU Usage: %.1f%%\n", percents[0]))
		}
	}

	if category == "all" || category == "memory" {
		v, err := mem.VirtualMemory()
		if err == nil {
			b.WriteString(fmt.Sprintf("  Memory: %.1f GB total / %.1f GB used (%.1f%%)\n",
				float64(v.Total)/1e9, float64(v.Used)/1e9, v.UsedPercent))
		}
	}

	if category == "all" || category == "disk" {
		parts, err := disk.Partitions(false)
		if err == nil {
			for _, part := range parts {
				usage, err := disk.Usage(part.Mountpoint)
				if err != nil {
					continue
				}
				b.WriteString(fmt.Sprintf("  Disk %s: %.1f GB total / %.1f GB used (%.1f%%)\n",
					part.Mountpoint, float64(usage.Total)/1e9, float64(usage.Used)/1e9, usage.UsedPercent))
			}
		}
	}

	return b.String(), nil
}

var _ tools.Tool = (*SystemInfoTool)(nil)
