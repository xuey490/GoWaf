// 数据库物理备份：SQLite 主库（站点/用户/规则/事件元数据等）的一致性快照。
//
// VACUUM INTO 生成紧凑的快照文件，写入期间不阻塞业务读写（WAL 模式）；
// 与规则 JSON 快照（tasks.backup_rules）、设置版本快照互补，构成完整灾备面。
// 备份目录默认 <数据目录>/backups/db/，滚动保留 N 份（文件名字典序=时间序）。
package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BackupDB 用 VACUUM INTO 把主库做一致性快照写到 dir/gowaf-YYYYMMDD-HHMMSS.db，
// 并滚动保留最新 keep 份（keep<=0 按 10 处理；dir 为空按库文件同级 backups/db/ 推导）。
// 参数 ctx：执行上下文；参数 dir：输出目录；参数 keep：保留份数。
// 返回：快照文件完整路径；目录创建或快照失败时返回错误。
// 同一秒内重复备份会覆盖同名文件（确定性文件名，字典序即时间序）。
func (s *Store) BackupDB(ctx context.Context, dir string, keep int) (string, error) {
	if keep <= 0 {
		keep = 10
	}
	if dir == "" {
		dir = filepath.Join(filepath.Dir(s.path), "backups", "db")
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("创建备份目录: %w", err)
	}
	target := filepath.Join(dir, "gowaf-"+time.Now().Format("20060102-150405")+".db")
	// 同秒重跑：VACUUM INTO 目标已存在时会报错，先移除旧快照（确定性覆盖语义）。
	_ = os.Remove(target)
	// VACUUM INTO 输出一致性快照，WAL 模式下不阻塞业务连接。
	if _, err := s.write.ExecContext(ctx, "VACUUM INTO ?", target); err != nil {
		return "", fmt.Errorf("VACUUM INTO %s: %w", target, err)
	}
	removed := pruneDBBackups(dir, keep)
	_ = removed
	return target, nil
}

// pruneDBBackups 滚动删除超出 keep 份数的旧库备份（按文件名升序删最旧）。
// 参数 dir：备份目录；参数 keep：保留份数。
// 返回：实际删除的文件数；目录不可读时返回 0。
func pruneDBBackups(dir string, keep int) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "gowaf-") || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names) // 文件名含时间戳，字典序=时间序
	removed := 0
	if excess := len(names) - keep; excess > 0 {
		for _, n := range names[:excess] {
			if err := os.Remove(filepath.Join(dir, n)); err == nil {
				removed++
			}
		}
	}
	return removed
}
