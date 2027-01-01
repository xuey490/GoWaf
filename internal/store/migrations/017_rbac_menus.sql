-- RBAC 菜单/角色管理：
--   1. 新建 sys_roles（角色）、sys_menus（菜单/目录/按钮/外链）、sys_role_menus（角色-菜单关联）；
--   2. sys_users 增加 role_id 列（绑定的角色）；
--   3. 种子两个内置角色，并把存量用户按旧 role 字符串映射到对应角色。
-- 菜单树种子（现有路由/按钮/权限）由 Go 侧 SeedBuiltinMenus 幂等导入，
-- 与二进制内置页面保持同步，迁移脚本只负责 schema 与角色基础数据。

-- 角色
CREATE TABLE IF NOT EXISTS sys_roles (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT    NOT NULL,
    code       TEXT    NOT NULL UNIQUE,
    remark     TEXT    NOT NULL DEFAULT '',
    builtin    INTEGER NOT NULL DEFAULT 0,
    status     INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_sys_roles_code ON sys_roles(code);

-- 菜单（menu_type: catalog 目录 / menu 菜单 / button 按钮 / link 外链）
CREATE TABLE IF NOT EXISTS sys_menus (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    parent_id   INTEGER NOT NULL DEFAULT 0,
    name        TEXT    NOT NULL,
    menu_type   TEXT    NOT NULL DEFAULT 'menu',
    path        TEXT    NOT NULL DEFAULT '',
    component   TEXT    NOT NULL DEFAULT '',
    perm_code   TEXT    NOT NULL DEFAULT '',
    icon        TEXT    NOT NULL DEFAULT '',
    sort_order  INTEGER NOT NULL DEFAULT 0,
    visible     INTEGER NOT NULL DEFAULT 1,
    status      INTEGER NOT NULL DEFAULT 1,
    builtin     INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL DEFAULT 0,
    updated_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_sys_menus_parent ON sys_menus(parent_id);
CREATE INDEX IF NOT EXISTS idx_sys_menus_perm ON sys_menus(perm_code);

-- 角色-菜单关联
CREATE TABLE IF NOT EXISTS sys_role_menus (
    role_id INTEGER NOT NULL,
    menu_id INTEGER NOT NULL,
    PRIMARY KEY (role_id, menu_id)
);
CREATE INDEX IF NOT EXISTS idx_sys_role_menus_menu ON sys_role_menus(menu_id);

-- 用户绑定角色：role_id = 0 表示未绑定（登录后按 viewer 兜底）
ALTER TABLE sys_users ADD COLUMN role_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_sys_users_role ON sys_users(role_id);

-- 内置角色：admin 拥有全部权限（代码层 bypass），viewer 只读。
-- 用显式 id 落库，保证下面存量用户映射的确定性。
INSERT OR IGNORE INTO sys_roles(id, name, code, remark, builtin, status, created_at, updated_at) VALUES
    (1, '超级管理员', 'admin',  '内置角色：拥有全部菜单与按钮权限', 1, 1, CAST(strftime('%s','now') AS INTEGER)*1000, CAST(strftime('%s','now') AS INTEGER)*1000),
    (2, '只读用户',   'viewer', '内置角色：仅查看控制台，无写操作权限', 1, 1, CAST(strftime('%s','now') AS INTEGER)*1000, CAST(strftime('%s','now') AS INTEGER)*1000);

-- 存量用户按旧 role 字符串映射到内置角色；role_id = 0 的兜底归入 viewer
UPDATE sys_users SET role_id = 1 WHERE role = 'admin';
UPDATE sys_users SET role_id = 2 WHERE role_id = 0;
