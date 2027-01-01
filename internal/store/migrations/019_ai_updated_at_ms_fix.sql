-- AI 相关表 updated_at 毫秒修复。
-- GORM 对名为 UpdatedAt 的 int64 字段有自动填充约定：Update/Updates 的列清单里
-- 不含 updated_at 时按 Unix 秒（10 位）回填，与全库毫秒（13 位，见 store.NowMS）
-- 精度冲突。此前助手对话完成回复（service.go 更新 message_count）、服务商/模型
-- 测试连通性（handler ai.go 更新 last_test_*）走的都是裸 Update，updated_at 被
-- 覆盖成秒级：前端按毫秒解析显示为 1970 年，列表按 updated_at DESC 排序时这些
-- 行沉底，表现为「最近的对话在历史弹窗里找不到」。
-- 模型已加 autoUpdateTime:milli 根治；本脚本把已落库的秒级值统一乘 1000 修回。
-- 阈值取 1e12（< 1e12 的毫秒时间戳早于 2001 年，本项目不存在该年代数据）。

UPDATE ai_conversations SET updated_at = updated_at * 1000
  WHERE updated_at > 0 AND updated_at < 1000000000000;

UPDATE ai_providers SET updated_at = updated_at * 1000
  WHERE updated_at > 0 AND updated_at < 1000000000000;

UPDATE ai_models SET updated_at = updated_at * 1000
  WHERE updated_at > 0 AND updated_at < 1000000000000;

UPDATE ai_rule_proposals SET updated_at = updated_at * 1000
  WHERE updated_at > 0 AND updated_at < 1000000000000;
