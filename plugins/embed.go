// Package plugins 内嵌官方示例插件脚本（*.lua）。
//
// 这些脚本在首次启动且 plugins 表为空时作为「禁用状态」种子写入数据库，
// 管理员可在控制台/API 审阅后启用；脚本本身是普通文本，可直接编辑。
package plugins

import "embed"

//go:embed *.lua
var FS embed.FS
