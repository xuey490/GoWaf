-- 菜单国际化：sys_menus 增加 title_key 列。
-- 内置菜单存前端语言包的 i18n key（如 menus.waf.dashboard），路由接口
-- /api/v3/system/menus 的 meta.title 优先下发该 key，前端 formatMenuTitle
-- 按 key 翻译，恢复中英文菜单切换；自建菜单 title_key 为空，直接显示 name 原文。
-- 内容刷新由 Go 侧 SeedBuiltinMenus 在启动时幂等完成。

ALTER TABLE sys_menus ADD COLUMN title_key TEXT NOT NULL DEFAULT '';
