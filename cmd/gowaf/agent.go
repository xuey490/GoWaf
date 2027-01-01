// `gowaf agent`：边缘节点代理子命令。
//
// 心跳注册 → 拉取主节点配置快照（版本变化时落盘并按需应用到本机）→
// 读取本地事件库并批量上报主节点。示例：
//
//	gowaf agent -master http://10.0.0.1:8899 -token <agent-token> -name edge-1 \
//	  -db /www/server/gowaf/data/gowaf.db -state /www/server/gowaf/data/agent-state.json \
//	  -config-out /www/server/gowaf/data/agent-config.json \
//	  -local-url http://127.0.0.1:8899 -local-token <local-api-token>
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"time"

	"gowaf/internal/nodeagent"
)

// runAgent 解析参数并运行节点代理（阻塞直到信号退出）。
func runAgent(args []string) {
	fs := flag.NewFlagSet("agent", flag.ExitOnError)
	master := fs.String("master", "http://127.0.0.1:8899", "主节点控制面地址")
	token := fs.String("token", os.Getenv("GOWAF_AGENT_TOKEN"), "节点 Agent 令牌（也可用环境变量 GOWAF_AGENT_TOKEN）")
	name := fs.String("name", "", "节点名称（必填，与主节点节点表唯一键一致）")
	address := fs.String("address", "", "上报的数据面地址（可选）")
	line := fs.String("line", "bgp", "线路：telecom/unicom/mobile/bgp")
	region := fs.String("region", "", "地域（可选）")
	interval := fs.Duration("interval", 10*time.Second, "轮询间隔")
	dbPath := fs.String("db", "", "本地事件库路径（如 data/gowaf.db；空=不上报事件）")
	statePath := fs.String("state", "", "状态文件路径（记录 lastEventId/configVersion；空=仅内存）")
	configOut := fs.String("config-out", "", "配置快照落盘路径（空=不落盘）")
	localURL := fs.String("local-url", "", "本机控制台地址（空=只拉取不应用）")
	localToken := fs.String("local-token", os.Getenv("GOWAF_LOCAL_TOKEN"), "本机 API Token（需 settings/rule/site 写权限）")
	once := fs.Bool("once", false, "只执行一轮（调试/测试用）")
	_ = fs.Parse(args)

	ag, err := nodeagent.New(nodeagent.Options{
		MasterURL: *master, Token: *token, Name: *name, Address: *address,
		Line: *line, Region: *region, Version: version, Interval: *interval,
		DBPath: *dbPath, StatePath: *statePath, ConfigOut: *configOut,
		LocalURL: *localURL, LocalToken: *localToken, Once: *once,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "参数错误: %v\n", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := ag.Run(ctx); err != nil {
		log.Fatalf("[agent] 执行失败: %v", err)
	}
}
