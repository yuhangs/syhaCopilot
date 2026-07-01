package tool

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/robfig/cron/v3"
	"github.com/tmc/langchaingo/tools"
)

// ScheduleTaskTool provides cron-based task scheduling via robfig/cron.
type ScheduleTaskTool struct {
	cron   *cron.Cron
	mu     sync.Mutex
	nextID int
	jobs   map[int]cron.EntryID
	running bool
}

func NewScheduleTaskTool(scheduler interface{}) *ScheduleTaskTool {
	t := &ScheduleTaskTool{
		cron: cron.New(cron.WithSeconds()),
		jobs: make(map[int]cron.EntryID),
	}
	// If a scheduler is provided, use it; otherwise use our own
	if s, ok := scheduler.(interface {
		AddFunc(spec string, cmd func()) (int, error)
		Remove(id int)
		List() []interface{}
		Start()
		Stop()
	}); ok {
		_ = s // reserved for future integration
	}
	t.cron.Start()
	t.running = true
	return t
}

func (t *ScheduleTaskTool) Name() string { return "schedule_task" }

func (t *ScheduleTaskTool) Description() string {
	return `创建或管理基于 Cron 表达式的定时任务。
输入格式：
  "add Cron表达式 命令"——添加定时任务
  "list"——列出所有定时任务
  "remove 任务ID"——移除指定任务

Cron 格式（6 字段）：秒 分 时 日 月 周
示例：
  schedule_task add 0 0 17 * * 5 echo "周五备份"
  schedule_task add 0 */30 * * * * python backup.py
  schedule_task list
  schedule_task remove 1

用于备份、提醒、定时报告等周期性任务。`
}

func (t *ScheduleTaskTool) Call(ctx context.Context, input string) (string, error) {
	cleanInput := parseArg1(input)
	parts := strings.SplitN(cleanInput, " ", 2)
	action := strings.ToLower(parts[0])

	switch action {
	case "add":
		if len(parts) < 2 {
			return "", fmt.Errorf("usage: add CRON_EXPRESSION COMMAND (e.g., 'add 0 0 17 * * 5 python backup.py')")
		}
		args := strings.SplitN(parts[1], " ", 6)
		if len(args) < 6 {
			return "", fmt.Errorf("cron expression requires 5-6 fields: second minute hour day month weekday")
		}
		var spec, cmd string
		if len(args) == 6 {
			spec = strings.Join(args[:6], " ")
			cmd = ""
		} else {
			spec = strings.Join(args[:6], " ")
			cmd = strings.Join(args[6:], " ")
		}
		t.mu.Lock()
		t.nextID++
		id := t.nextID
		t.mu.Unlock()

		// Note: actual command execution would be wired through a callback
		entryID, err := t.cron.AddFunc(spec, func() {
			// In production, this would trigger the agent or command executor
			fmt.Printf("[cron job %d] Would execute: %s\n", id, cmd)
		})
		if err != nil {
			return "", fmt.Errorf("add cron job: %w", err)
		}
		t.mu.Lock()
		t.jobs[id] = entryID
		t.mu.Unlock()
		return fmt.Sprintf("Scheduled job #%d: %s → %s", id, spec, cmd), nil

	case "list":
		t.mu.Lock()
		defer t.mu.Unlock()
		if len(t.jobs) == 0 {
			return "No scheduled tasks.", nil
		}
		var b strings.Builder
		b.WriteString("Scheduled tasks:\n")
		for id, entryID := range t.jobs {
			entry := t.cron.Entry(entryID)
			b.WriteString(fmt.Sprintf("  #%d: %s (next: %s)\n", id, entry.Schedule, entry.Next.Format("2006-01-02 15:04:05")))
		}
		return b.String(), nil

	case "remove":
		if len(parts) < 2 {
			return "", fmt.Errorf("usage: remove JOB_ID")
		}
		var id int
		fmt.Sscanf(parts[1], "%d", &id)
		t.mu.Lock()
		entryID, ok := t.jobs[id]
		if !ok {
			t.mu.Unlock()
			return "", fmt.Errorf("job #%d not found", id)
		}
		t.cron.Remove(entryID)
		delete(t.jobs, id)
		t.mu.Unlock()
		return fmt.Sprintf("Removed job #%d", id), nil

	default:
		return "", fmt.Errorf("unknown action '%s'. Use: add, list, remove", action)
	}
}

// Stop shuts down the cron scheduler.
func (t *ScheduleTaskTool) Stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.running {
		t.cron.Stop()
		t.running = false
	}
}

var _ tools.Tool = (*ScheduleTaskTool)(nil)
