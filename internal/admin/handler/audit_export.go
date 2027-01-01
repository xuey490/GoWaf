// 审计日志 CSV 导出：与 /api/audit 列表一致的过滤口径（时间区间 + 操作者/动作/对象），
// 供合规取证下载。查询按 id 升序分批滚动，单次导出上限 10 万行，超限截断。
package handler

import (
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"gowaf/internal/store/model"
)

// auditExportMaxRows 单次导出的行数上限。
const auditExportMaxRows = 100000

// auditExportBatch 每批查询的行数（滚动拉取，避免一次性载入内存）。
const auditExportBatch = 200

// AuditExport 导出审计日志 CSV（带 UTF-8 BOM，Excel 直接打开不乱码）。
// 参数 c：Gin 上下文，过滤参数与 AuditList 相同：from/to（毫秒时间戳，可空）、
// operator（模糊）、action 与 object（精确）；忽略分页参数。
// 返回：无（直接向响应流写出 CSV 附件；查询失败提前结束输出）。
// 路由：GET /api/audit/export（audit:read，路由层挂权限）。
func (s *Server) AuditExport(c *gin.Context) {
	from, to, _ := parseRange(c)

	q := s.Store.Gorm().Model(&model.AuditLog{}).
		Where("ts >= ? AND ts <= ?", from, to)
	if op := strings.TrimSpace(c.Query("operator")); op != "" {
		q = q.Where("operator LIKE ?", "%"+op+"%")
	}
	if act := c.Query("action"); act != "" {
		q = q.Where("action = ?", act)
	}
	if obj := c.Query("object"); obj != "" {
		q = q.Where("object = ?", obj)
	}

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition",
		fmt.Sprintf("attachment; filename=audit-%s.csv", time.Now().Format("20060102-150405")))
	// BOM 让 Excel 正确识别 UTF-8
	_, _ = c.Writer.Write([]byte{0xEF, 0xBB, 0xBF})

	w := csv.NewWriter(c.Writer)
	_ = w.Write([]string{"ID", "时间", "操作人", "来源IP", "动作", "对象", "对象ID", "结果", "变更前", "变更后"})

	exported := 0
	for exported < auditExportMaxRows {
		var rows []model.AuditLog
		if err := q.Order("id ASC").Offset(exported).Limit(auditExportBatch).Find(&rows).Error; err != nil || len(rows) == 0 {
			break
		}
		for _, r := range rows {
			_ = w.Write([]string{
				strconv.FormatUint(uint64(r.ID), 10),
				time.UnixMilli(r.TS).Format("2006-01-02 15:04:05"),
				r.Operator, r.ClientIP, r.Action, r.Object, r.ObjectID, r.Result,
				truncCSVCell(r.Before), truncCSVCell(r.After),
			})
			exported++
		}
		if len(rows) < auditExportBatch {
			break
		}
	}
	w.Flush()
}

// truncCSVCell 单元格截断：快照字段可能接近 4KB，Excel 单元格上限 32767 字符，
// 超长按 rune 截到 1000 并标注，避免撑爆表格工具。
func truncCSVCell(s string) string {
	const limit = 1000
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit]) + "…(截断)"
}
