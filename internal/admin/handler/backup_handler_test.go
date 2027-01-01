package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"gowaf/internal/store"
)

// newBackupTestServer 建带 BackupDir 的测试服务器与路由。
func newBackupTestServer(t *testing.T) (*Server, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	st, err := store.Open(t.TempDir() + "/main.db")
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	s := New(Deps{Store: st, BackupDir: t.TempDir()})
	r := gin.New()
	r.GET("/api/backups", s.BackupList)
	r.POST("/api/backups/run", s.BackupRun)
	r.GET("/api/backups/download", s.BackupDownload)
	r.DELETE("/api/backups/:name", s.BackupDelete)
	return s, r
}

// backupDo 发起请求。
func backupDo(r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	r.ServeHTTP(w, req)
	return w
}

// TestBackupFlow 备份 → 列表 → 下载 → 删除 全链路。
func TestBackupFlow(t *testing.T) {
	s, r := newBackupTestServer(t)

	w := backupDo(r, http.MethodPost, "/api/backups/run?keep=2")
	if w.Code != http.StatusOK {
		t.Fatalf("备份状态码 = %d body=%s", w.Code, w.Body.String())
	}

	w = backupDo(r, http.MethodGet, "/api/backups")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "gowaf-") {
		t.Fatalf("列表应含备份: code=%d body=%s", w.Code, w.Body.String())
	}

	// 提取文件名（列表 JSON 简单解析）
	name := extractBackupName(w.Body.String())
	if name == "" {
		t.Fatalf("未能从列表解析文件名: %s", w.Body.String())
	}

	w = backupDo(r, http.MethodGet, "/api/backups/download?name="+name)
	if w.Code != http.StatusOK {
		t.Fatalf("下载状态码 = %d", w.Code)
	}
	if _, err := osStatDB(s, name); err != nil {
		t.Fatalf("下载后文件应存在: %v", err)
	}

	w = backupDo(r, http.MethodGet, "/api/backups/download?name=../etc/passwd")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("穿越文件名应 400, got %d", w.Code)
	}

	w = backupDo(r, http.MethodDelete, "/api/backups/"+name)
	if w.Code != http.StatusOK {
		t.Fatalf("删除状态码 = %d body=%s", w.Code, w.Body.String())
	}
	w = backupDo(r, http.MethodDelete, "/api/backups/"+name)
	if w.Code != http.StatusNotFound {
		t.Fatalf("重复删除应 404, got %d", w.Code)
	}
}

// extractBackupName 从列表 JSON 提取第一个备份文件名（简单字符串截取）。
func extractBackupName(body string) string {
	const key = `"name":"gowaf-`
	i := strings.Index(body, key)
	if i < 0 {
		return ""
	}
	rest := body[i+len(key):]
	j := strings.Index(rest, `"`)
	if j < 0 {
		return ""
	}
	return "gowaf-" + rest[:j]
}

// osStatDB 校验备份文件存在。
func osStatDB(s *Server, name string) (os.FileInfo, error) {
	return os.Stat(filepath.Join(s.BackupDir, "db", name))
}

// TestBackupEmptyList 空目录列表返回空数组而非报错。
func TestBackupEmptyList(t *testing.T) {
	_, r := newBackupTestServer(t)
	w := backupDo(r, http.MethodGet, "/api/backups")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "list") {
		t.Fatalf("空列表应 200: code=%d body=%s", w.Code, w.Body.String())
	}
}
