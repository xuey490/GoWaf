package model

// Plugin 运行时插件：一段受限 Lua 脚本，在事件落库后异步执行（日志/封禁/HTTP 联动）。
//
// 安全边界：脚本运行在沙箱（无 os/io/require/loadfile，超时中断）；可调用的能力由
// Permissions 白名单控制（log/ban/http），http 还受 HttpHosts 主机白名单与私网拦截约束。
// 插件永不进入数据面热路径：Manager.Offer 只做非阻塞入队，队列满直接丢弃并计数。
type Plugin struct {
	ID          uint   `gorm:"primaryKey;autoIncrement" json:"id"`                                   // 主键，自增
	Name        string `gorm:"column:name;size:64;not null;uniqueIndex" json:"name"`                 // 插件名，唯一
	Description string `gorm:"column:description;size:255;not null;default:''" json:"description"`   // 说明
	Script      string `gorm:"column:script;type:text;not null" json:"script"`                       // Lua 脚本源码
	Enabled     int    `gorm:"column:enabled;not null;default:0" json:"enabled"`                     // 是否启用
	Permissions string `gorm:"column:permissions;size:64;not null;default:'log'" json:"permissions"` // 权限：log,ban,http
	HTTPHosts   string `gorm:"column:http_hosts;size:512;not null;default:''" json:"httpHosts"`      // http 权限允许访问的主机（逗号分隔，支持 *.suffix）
	TimeoutMS   int    `gorm:"column:timeout_ms;not null;default:300" json:"timeoutMs"`              // 单次执行超时（毫秒，50~2000）
	RunCount    int64  `gorm:"column:run_count;not null;default:0" json:"runCount"`                  // 累计执行次数
	ErrorCount  int64  `gorm:"column:error_count;not null;default:0" json:"errorCount"`              // 累计执行错误次数
	BanCount    int64  `gorm:"column:ban_count;not null;default:0" json:"banCount"`                  // 累计封禁次数
	LastError   string `gorm:"column:last_error;size:512;not null;default:''" json:"lastError"`      // 最近一次错误
	LastRunAt   int64  `gorm:"column:last_run_at;not null;default:0" json:"lastRunAt"`               // 最近一次执行时间（Unix 毫秒）
	CreatedAt   int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`                // 创建时间（Unix 毫秒）
	UpdatedAt   int64  `gorm:"column:updated_at;not null;default:0" json:"updatedAt"`                // 更新时间（Unix 毫秒）
}

// TableName 指定 Plugin 模型对应的数据库表名。
func (Plugin) TableName() string { return "plugins" }
