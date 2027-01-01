// 数据库备份管理：列表 / 立即备份 / 下载 / 删除。
//
// 备份文件是 store.BackupDB 产生的 gowaf-YYYYMMDD-HHMMSS.db 一致性快照，
// 目录 <BackupDir>/db/。下载与删除做文件名白名单校验（正则锁定确定性命名），
// 杜绝路径穿越；权限在路由层挂 settings:write（读列表也归运维域，同权限）。
package handler

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"

	"github.com/gin-gonic/gin"

	"gowaf/internal/admin/response"
)

// backupNameRe 备份文件名白名单：gowaf-YYYYMMDD-HHMMSS.db。
var backupNameRe = regexp.MustCompile(`^gowaf-\d{8}-\d{6}\.db$`)

// dbBackupDir 库备份输出目录。
func (s *Server) dbBackupDir() string {
	return filepath.Join(s.BackupDir, "db")
}

// BackupList 列出全部库备份文件（按时间倒序）。
// 路由：GET /api/backups。
func (s *Server) BackupList(c *gin.Context) {
	entries, err := os.ReadDir(s.dbBackupDir())
	if err != nil {
		// 目录不存在 = 还没有备份，返回空列表而非报错
		response.OK(c, gin.H{"list": []gin.H{}})
		return
	}
	type item struct {
		Name     string `json:"name"`
		Size     int64  `json:"size"`
		Modified int64  `json:"modified"`
	}
	list := make([]item, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !backupNameRe.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		list = append(list, item{Name: e.Name(), Size: info.Size(), Modified: info.ModTime().UnixMilli()})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name > list[j].Name })
	response.OK(c, gin.H{"list": list})
}

// BackupRun 立即执行一次库备份（保留份数可用 keep 查询参数覆盖，1~100）。
// 路由：POST /api/backups/run。
func (s *Server) BackupRun(c *gin.Context) {
	keep := 10
	if v, err := strconv.Atoi(c.Query("keep")); err == nil && v >= 1 && v <= 100 {
		keep = v
	}
	if s.BackupDir == "" {
		response.Internal(c, "备份目录未配置")
		return
	}
	name, err := s.Store.BackupDB(c.Request.Context(), s.dbBackupDir(), keep)
	if err != nil {
		s.failDB(c, err)
		return
	}
	response.OK(c, gin.H{"name": filepath.Base(name)})
}

// BackupDownload 下载一份库备份（附件形式）。
// 路由：GET /api/backups/download?name=gowaf-YYYYMMDD-HHMMSS.db。
func (s *Server) BackupDownload(c *gin.Context) {
	name := c.Query("name")
	if !backupNameRe.MatchString(name) {
		response.BadRequest(c, "非法文件名")
		return
	}
	p := filepath.Join(s.dbBackupDir(), name)
	if _, err := os.Stat(p); err != nil {
		response.NotFound(c, "备份不存在")
		return
	}
	c.FileAttachment(p, name)
}

// BackupDelete 删除一份库备份。
// 路由：DELETE /api/backups/:name。
func (s *Server) BackupDelete(c *gin.Context) {
	name := c.Param("name")
	if !backupNameRe.MatchString(name) {
		response.BadRequest(c, "非法文件名")
		return
	}
	if err := os.Remove(filepath.Join(s.dbBackupDir(), name)); err != nil {
		if os.IsNotExist(err) {
			response.NotFound(c, "备份不存在")
		} else {
			s.failDB(c, err)
		}
		return
	}
	response.OK(c, gin.H{"deleted": name})
}
