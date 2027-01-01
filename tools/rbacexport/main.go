// rbacexport 在开发机与服务器之间迁移 RBAC 三表数据：
//
//	dump:   go run ./tools/rbacexport -src data/waf.db -out rbac_data.sql
//	import: ./rbacexport -dst data/waf.db -file rbac_data.sql
//
// dump 把 sys_roles / sys_menus / sys_role_menus 全量导出为带显式主键的
// DELETE+INSERT 语句（语句间以 ----SPLIT---- 行分隔，避免值内分号干扰），
// 并附带 sys_users 的 role_id 映射（按 user_name 定位的 UPDATE），
// 保证服务器端绑定关系与开发机一致。import 在目标库上以单事务回放。
package main

import (
	"bufio"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	_ "github.com/glebarez/go-sqlite"
)

// splitMarker 语句分隔标记：dump 与 import 两端共同约定。
const splitMarker = "----SPLIT----"

func main() {
	src := flag.String("src", "", "dump 模式：源 SQLite 库路径")
	dst := flag.String("dst", "", "import 模式：目标 SQLite 库路径")
	out := flag.String("out", "rbac_data.sql", "dump 模式：输出 SQL 文件")
	file := flag.String("file", "rbac_data.sql", "import 模式：输入 SQL 文件")
	flag.Parse()

	switch {
	case *src != "":
		if err := dump(*src, *out); err != nil {
			log.Fatalf("dump 失败: %v", err)
		}
		fmt.Println("已导出:", *out)
	case *dst != "":
		if err := importSQL(*dst, *file); err != nil {
			log.Fatalf("import 失败: %v", err)
		}
		fmt.Println("已导入:", *file)
	default:
		flag.Usage()
		os.Exit(2)
	}
}

// dump 全量导出三张 RBAC 表与用户角色绑定映射。
func dump(srcPath, outPath string) error {
	db, err := sql.Open("sqlite", srcPath)
	if err != nil {
		return err
	}
	defer db.Close()

	var stmts []string
	// 先删子表再删主表，导入顺序反之，避开外键/关联残留
	stmts = append(stmts,
		"DELETE FROM sys_role_menus",
		"DELETE FROM sys_menus",
		"DELETE FROM sys_roles",
	)

	// 角色
	rows, err := db.Query(`SELECT id,name,code,remark,builtin,status,created_at,updated_at FROM sys_roles ORDER BY id`)
	if err != nil {
		return fmt.Errorf("读 sys_roles: %w", err)
	}
	for rows.Next() {
		var id, builtin, status, createdAt, updatedAt int64
		var name, code, remark string
		if err := rows.Scan(&id, &name, &code, &remark, &builtin, &status, &createdAt, &updatedAt); err != nil {
			rows.Close()
			return err
		}
		stmts = append(stmts, fmt.Sprintf(
			"INSERT INTO sys_roles(id,name,code,remark,builtin,status,created_at,updated_at) VALUES(%d,%s,%s,%s,%d,%d,%d,%d)",
			id, q(name), q(code), q(remark), builtin, status, createdAt, updatedAt))
	}
	rows.Close()

	// 菜单
	rows, err = db.Query(`SELECT id,parent_id,name,menu_type,path,component,perm_code,title_key,icon,sort_order,visible,status,builtin,created_at,updated_at FROM sys_menus ORDER BY id`)
	if err != nil {
		return fmt.Errorf("读 sys_menus: %w", err)
	}
	for rows.Next() {
		var id, parentID, sortOrder, visible, status, builtin, createdAt, updatedAt int64
		var name, menuType, path, component, permCode, titleKey, icon string
		if err := rows.Scan(&id, &parentID, &name, &menuType, &path, &component, &permCode, &titleKey, &icon, &sortOrder, &visible, &status, &builtin, &createdAt, &updatedAt); err != nil {
			rows.Close()
			return err
		}
		stmts = append(stmts, fmt.Sprintf(
			"INSERT INTO sys_menus(id,parent_id,name,menu_type,path,component,perm_code,title_key,icon,sort_order,visible,status,builtin,created_at,updated_at) VALUES(%d,%d,%s,%s,%s,%s,%s,%s,%s,%d,%d,%d,%d,%d,%d)",
			id, parentID, q(name), q(menuType), q(path), q(component), q(permCode), q(titleKey), q(icon), sortOrder, visible, status, builtin, createdAt, updatedAt))
	}
	rows.Close()

	// 角色-菜单授权
	rows, err = db.Query(`SELECT role_id,menu_id FROM sys_role_menus ORDER BY role_id,menu_id`)
	if err != nil {
		return fmt.Errorf("读 sys_role_menus: %w", err)
	}
	for rows.Next() {
		var roleID, menuID int64
		if err := rows.Scan(&roleID, &menuID); err != nil {
			rows.Close()
			return err
		}
		stmts = append(stmts, fmt.Sprintf(
			"INSERT INTO sys_role_menus(role_id,menu_id) VALUES(%d,%d)", roleID, menuID))
	}
	rows.Close()

	// 用户绑定映射：按用户名定位更新（只在目标库存在同名用户时生效）
	rows, err = db.Query(`SELECT user_name,role_id FROM sys_users WHERE deleted_at = 0 ORDER BY id`)
	if err != nil {
		return fmt.Errorf("读 sys_users: %w", err)
	}
	for rows.Next() {
		var roleID int64
		var userName string
		if err := rows.Scan(&userName, &roleID); err != nil {
			rows.Close()
			return err
		}
		stmts = append(stmts, fmt.Sprintf(
			"UPDATE sys_users SET role_id=%d WHERE user_name=%s", roleID, q(userName)))
	}
	rows.Close()

	return writeSQL(outPath, stmts)
}

// importSQL 在目标库单事务内回放 dump 产生的语句。
func importSQL(dstPath, filePath string) error {
	body, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", dstPath)
	if err != nil {
		return err
	}
	defer db.Close()

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	applied := 0
	for _, stmt := range strings.Split(string(body), splitMarker) {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}
		if _, err := tx.Exec(stmt); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("执行失败 [%s...]: %w", truncate(stmt, 60), err)
		}
		applied++
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	fmt.Printf("import 完成: %d 条语句\n", applied)
	return nil
}

// writeSQL 用分隔标记把语句写入文件。
func writeSQL(outPath string, stmts []string) error {
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	for i, stmt := range stmts {
		if i > 0 {
			if _, err := w.WriteString(splitMarker + "\n"); err != nil {
				return err
			}
		}
		if _, err := w.WriteString(stmt + ";\n"); err != nil {
			return err
		}
	}
	return w.Flush()
}

// q 把字符串转成 SQL 字面量（单引号翻倍），空串显式 ''。
func q(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// truncate 按 rune 截断错误提示文本。
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
