package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBackupDBAndRotate 备份生成、命名与滚动保留。
func TestBackupDBAndRotate(t *testing.T) {
	st, err := Open(t.TempDir() + "/main.db")
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	defer st.Close()
	dir := t.TempDir()

	// 首次备份
	name, err := st.BackupDB(context.Background(), dir, 2)
	if err != nil {
		t.Fatalf("备份失败: %v", err)
	}
	if !strings.Contains(name, "gowaf-") || !strings.HasSuffix(name, ".db") {
		t.Fatalf("备份命名不符: %s", name)
	}
	if _, err := os.Stat(name); err != nil {
		t.Fatalf("快照文件不存在: %v", err)
	}

	// 连续备份触发轮转：keep=2 时最多留 2 份
	for i := 0; i < 3; i++ {
		if _, err := st.BackupDB(context.Background(), dir, 2); err != nil {
			t.Fatalf("第 %d 次备份失败: %v", i+2, err)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) > 2 {
		t.Fatalf("轮转后应 ≤2 份, got %d", len(entries))
	}

	// Path 访问器与实际库文件一致
	if st.Path() == "" || !strings.HasSuffix(st.Path(), "main.db") {
		t.Fatalf("Path 访问器异常: %q", st.Path())
	}
	_ = filepath.Base(st.Path())
}
