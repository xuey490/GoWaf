package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gowaf/internal/store"
)

// TestRunBackupDB backup_db 任务：产物落 <backupDir>/db/ 并遵守 keep。
func TestRunBackupDB(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/main.db")
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	defer st.Close()
	backupDir := t.TempDir()
	r := New(st, backupDir)
	if err := r.EnsureSeeded(); err != nil {
		t.Fatalf("种子任务失败: %v", err)
	}

	res, err := r.Run(TaskBackupDB)
	if err != nil {
		t.Fatalf("backup_db 执行失败: %v", err)
	}
	if !strings.Contains(res, "已备份主库") {
		t.Fatalf("结果文案不符: %s", res)
	}
	dbDir := filepath.Join(backupDir, "db")
	entries, _ := os.ReadDir(dbDir)
	if len(entries) != 1 {
		t.Fatalf("应有 1 份快照, got %d", len(entries))
	}

	// keep=1 时轮转：连跑多次后仍只 1 份（同秒覆盖 + 滚动删除）
	if err := r.Update(TaskBackupDB, nil, nil, map[string]any{"keep": float64(1)}); err != nil {
		t.Fatalf("更新参数失败: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := r.Run(TaskBackupDB); err != nil {
			t.Fatalf("第 %d 次执行失败: %v", i+1, err)
		}
	}
	entries, _ = os.ReadDir(dbDir)
	if len(entries) > 1 {
		t.Fatalf("keep=1 轮转后应 ≤1 份, got %d", len(entries))
	}
}

// TestRunSyncRulePacks 钩子未装配与装配两种路径。
func TestRunSyncRulePacks(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/main.db")
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	defer st.Close()
	r := New(st, t.TempDir())
	if err := r.EnsureSeeded(); err != nil {
		t.Fatalf("种子任务失败: %v", err)
	}

	// 未装配：成功返回说明文案
	orig := RulePackSyncRunner
	t.Cleanup(func() { RulePackSyncRunner = orig })
	RulePackSyncRunner = nil
	res, err := r.Run(TaskSyncRulePacks)
	if err != nil || !strings.Contains(res, "未装配") {
		t.Fatalf("未装配应成功+提示: res=%q err=%v", res, err)
	}

	// 装配：透传参数并按返回值归类
	var gotParams map[string]any
	RulePackSyncRunner = func(_ context.Context, params map[string]any) error {
		gotParams = params
		return errors.New("boom")
	}
	if _, err := r.Run(TaskSyncRulePacks); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("执行体错误应上抛: %v", err)
	}
	_ = gotParams
}

// TestValidParamsBatch 新任务参数校验。
func TestValidParamsBatch(t *testing.T) {
	if msg := validParams(TaskBackupDB, map[string]float64{}); !strings.Contains(msg, "keep") {
		t.Fatalf("缺 keep 应报错: %s", msg)
	}
	if msg := validParams(TaskBackupDB, map[string]float64{"keep": 0}); !strings.Contains(msg, "1~100") {
		t.Fatalf("keep=0 应报错: %s", msg)
	}
	if msg := validParams(TaskBackupDB, map[string]float64{"keep": 10}); msg != "" {
		t.Fatalf("合法 keep 应通过: %s", msg)
	}
	if msg := validParams(TaskSyncRulePacks, map[string]float64{"packID": -1}); !strings.Contains(msg, "packID") {
		t.Fatalf("负 packID 应报错: %s", msg)
	}
	if msg := validParams(TaskSyncRulePacks, map[string]float64{}); msg != "" {
		t.Fatalf("空参数应通过: %s", msg)
	}
}
