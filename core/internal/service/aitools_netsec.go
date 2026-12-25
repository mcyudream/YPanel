// aitools_netsec.go AI 工具：防火墙/NAT/Hosts/DNS/计划任务（M31）。
package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/shared/dto"
)

// aiToolsNetSec 网络安全工具集。
func (s *AIService) aiToolsNetSec(ctx context.Context) []aiToolDef {
	return []aiToolDef{
		{
			Name: "get_network_security", Module: aiModNetSec, Risk: aiRiskRead,
			Desc:       "聚合查询网络安全配置：防火墙状态与放行规则、NAT 转发规则、Hosts 解析记录、内网 DNS 记录。input 传 {}。",
			Parameters: schObj(map[string]any{"node": schStr("目标节点 ID（list_nodes 返回数组项的 id；local=本机；不要传节点名）")}),
			Fn: func(ctx context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					Node string `json:"node"`
				}](input)
				if err != nil {
					return "", err
				}
				nodeId := p.Node
				if nodeId == "" {
					nodeId = "local"
				}
				fw, nerr := s.fw.WithNode(nodeId)
				if nerr != nil {
					return "", nerr
				}
				out := map[string]any{}
				if st, err := fw.Status(ctx); err == nil {
					out["firewall"] = st
				} else {
					out["firewall"] = "查询失败: " + err.Error()
				}
				if rules, err := s.nat.List(nodeId); err == nil {
					out["natRules"] = rules
				}
				if hrs, err := s.hosts.ListRecords(); err == nil {
					out["hostsRecords"] = hrs
				}
				if drs, err := s.dns.ListRecords(); err == nil {
					out["dnsRecords"] = drs
				}
				return toolOut(out)
			},
		},
		{
			Name: "firewall_rule_add", Module: aiModNetSec, Risk: aiRiskWrite,
			Desc: "放行防火墙端口。input JSON：{\"port\":\"80 或 3000:3010\",\"proto\":\"tcp|udp\"}",
			Parameters: schObj(map[string]any{
				"port": schStr("端口或端口段"), "proto": schEnum("协议", "tcp", "udp"), "node": schStr("目标节点 ID（list_nodes 返回数组项的 id；local=本机；不要传节点名）"),
			}, "port", "proto", "node"),
			Fn: func(_ context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					Port  string `json:"port"`
					Proto string `json:"proto"`
					Node  string `json:"node"`
				}](input)
				if err != nil {
					return "", err
				}
				if p.Proto != "tcp" && p.Proto != "udp" {
					p.Proto = "tcp"
				}
				fw, nerr := s.fw.WithNode(p.Node)
				if nerr != nil {
					return "", nerr
				}
				if err := fw.Allow(ctx, p.Port, p.Proto); err != nil {
					return "", err
				}
				return fmt.Sprintf("防火墙已放行 %s/%s", p.Port, p.Proto), nil
			},
		},
		{
			Name: "firewall_rule_remove", Module: aiModNetSec, Risk: aiRiskDanger,
			Desc:       "删除防火墙放行规则（编号见 get_network_security，误删可能锁死访问，会先向用户确认）。input JSON：{\"number\":规则编号}",
			Parameters: schObj(map[string]any{"number": schInt("规则编号"), "node": schStr("目标节点 ID（list_nodes 返回数组项的 id；local=本机；不要传节点名）")}, "number", "node"),
			Fn: func(_ context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					Number int    `json:"number"`
					Node   string `json:"node"`
				}](input)
				if err != nil {
					return "", err
				}
				fw, nerr := s.fw.WithNode(p.Node)
				if nerr != nil {
					return "", nerr
				}
				if err := fw.DeleteRule(ctx, p.Number); err != nil {
					return "", err
				}
				return fmt.Sprintf("已删除防火墙规则 #%d", p.Number), nil
			},
		},
		{
			Name: "nat_rule_save", Module: aiModNetSec, Risk: aiRiskWrite,
			Desc: "新建/更新 NAT 端口转发规则（保存后自动下发 iptables）。input JSON：{\"id\":更新时传,\"name\":\"规则名\",\"protocol\":\"tcp|udp\",\"listenPort\":8080,\"targetIp\":\"10.0.0.2\",\"targetPort\":80,\"enabled\":true}",
			Parameters: schObj(map[string]any{
				"id": schInt("更新已有规则时传"), "name": schStr("规则名"), "protocol": schEnum("协议", "tcp", "udp"),
				"listenPort": schInt("监听端口"), "targetIp": schStr("目标 IP"), "targetPort": schInt("目标端口"),
				"enabled": schBool("启用"), "node": schStr("目标节点 ID（list_nodes 返回数组项的 id；local=本机；不要传节点名）"),
			}, "name", "protocol", "listenPort", "targetIp", "targetPort", "node"),
			Fn: func(_ context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					ID         uint   `json:"id"`
					Name       string `json:"name"`
					Protocol   string `json:"protocol"`
					ListenPort int    `json:"listenPort"`
					TargetIP   string `json:"targetIp"`
					TargetPort int    `json:"targetPort"`
					Enabled    *bool  `json:"enabled"`
					Node       string `json:"node"`
				}](input)
				if err != nil {
					return "", err
				}
				enabled := true
				if p.Enabled != nil {
					enabled = *p.Enabled
				}
				nodeId := p.Node
				if nodeId == "" {
					nodeId = "local"
				}
				rule := &model.NatForwardRule{
					NodeID: nodeId, Name: p.Name, Protocol: p.Protocol,
					ListenPort: p.ListenPort, TargetIP: p.TargetIP, TargetPort: p.TargetPort, Enabled: enabled,
				}
				if p.ID > 0 {
					rule.ID = p.ID
				}
				if _, warns, err := s.nat.Save(ctx, rule); err != nil {
					return "", err
				} else if len(warns) > 0 {
					return fmt.Sprintf("规则已保存（警告: %s）", strings.Join(warns, "；")), nil
				}
				return "NAT 规则已保存并下发", nil
			},
		},
		{
			Name: "nat_rule_remove", Module: aiModNetSec, Risk: aiRiskDanger,
			Desc:       "删除 NAT 转发规则（对应转发立即失效，会先向用户确认）。input JSON：{\"id\":规则ID}",
			Parameters: schObj(map[string]any{"id": schInt("规则 ID")}, "id"),
			Fn: func(_ context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					ID uint `json:"id"`
				}](input)
				if err != nil {
					return "", err
				}
				if _, err := s.nat.Delete(ctx, p.ID); err != nil {
					return "", err
				}
				return fmt.Sprintf("NAT 规则 %d 已删除", p.ID), nil
			},
		},
		{
			Name: "hosts_record_save", Module: aiModNetSec, Risk: aiRiskWrite,
			Desc: "新建/更新 Hosts 解析记录（自动下发到托管节点 /etc/hosts）。input JSON：{\"id\":更新时传,\"ip\":\"10.0.0.2\",\"hostnames\":\"a.internal b.internal\",\"comment\":\"备注\",\"enabled\":true}",
			Parameters: schObj(map[string]any{
				"id": schInt("更新已有记录时传"), "ip": schStr("IP 地址"), "hostnames": schStr("主机名，空格分隔多个"),
				"comment": schStr("备注"), "enabled": schBool("启用"),
			}, "ip", "hostnames"),
			Fn: func(_ context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					ID        uint   `json:"id"`
					IP        string `json:"ip"`
					Hostnames string `json:"hostnames"`
					Comment   string `json:"comment"`
					Enabled   *bool  `json:"enabled"`
				}](input)
				if err != nil {
					return "", err
				}
				enabled := true
				if p.Enabled != nil {
					enabled = *p.Enabled
				}
				rec := &model.HostRecord{IP: p.IP, Hostnames: p.Hostnames, Comment: p.Comment, Enabled: enabled}
				if p.ID > 0 {
					rec.ID = p.ID
				}
				if _, err := s.hosts.SaveRecord(ctx, rec); err != nil {
					return "", err
				}
				return "Hosts 记录已保存并下发", nil
			},
		},
		{
			Name: "hosts_record_remove", Module: aiModNetSec, Risk: aiRiskDanger,
			Desc:       "删除 Hosts 解析记录（依赖该记录的服务会解析失败，会先向用户确认）。input JSON：{\"id\":记录ID}",
			Parameters: schObj(map[string]any{"id": schInt("记录 ID")}, "id"),
			Fn: func(_ context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					ID uint `json:"id"`
				}](input)
				if err != nil {
					return "", err
				}
				if err := s.hosts.DeleteRecord(ctx, p.ID); err != nil {
					return "", err
				}
				return fmt.Sprintf("Hosts 记录 %d 已删除", p.ID), nil
			},
		},
		{
			Name: "dns_record_save", Module: aiModNetSec, Risk: aiRiskWrite,
			Desc: "新建/更新内网 DNS 解析记录（dnsmasq，保存后自动部署）。input JSON：{\"id\":更新时传,\"type\":\"address|cname|txt\",\"domain\":\"nas.internal\",\"target\":\"10.0.0.2\",\"enabled\":true}",
			Parameters: schObj(map[string]any{
				"id": schInt("更新已有记录时传"), "type": schEnum("记录类型", "address", "cname", "txt"),
				"domain": schStr("域名"), "target": schStr("目标（IP/主机名/文本）"), "enabled": schBool("启用"),
			}, "type", "domain", "target"),
			Fn: func(_ context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					ID      uint   `json:"id"`
					Type    string `json:"type"`
					Domain  string `json:"domain"`
					Target  string `json:"target"`
					Enabled *bool  `json:"enabled"`
				}](input)
				if err != nil {
					return "", err
				}
				enabled := true
				if p.Enabled != nil {
					enabled = *p.Enabled
				}
				rec := &model.DnsRecord{Type: p.Type, Domain: p.Domain, Target: p.Target, Enabled: enabled}
				if p.ID > 0 {
					rec.ID = p.ID
				}
				if _, err := s.dns.SaveRecord(ctx, rec); err != nil {
					return "", err
				}
				return "DNS 记录已保存", nil
			},
		},
		{
			Name: "dns_record_remove", Module: aiModNetSec, Risk: aiRiskDanger,
			Desc:       "删除内网 DNS 解析记录（依赖该记录的访问会失败，会先向用户确认）。input JSON：{\"id\":记录ID}",
			Parameters: schObj(map[string]any{"id": schInt("记录 ID")}, "id"),
			Fn: func(_ context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					ID uint `json:"id"`
				}](input)
				if err != nil {
					return "", err
				}
				if err := s.dns.DeleteRecord(ctx, p.ID); err != nil {
					return "", err
				}
				return fmt.Sprintf("DNS 记录 %d 已删除", p.ID), nil
			},
		},
	}
}

// aiToolsTasks 计划任务工具集。
func (s *AIService) aiToolsTasks(ctx context.Context) []aiToolDef {
	return []aiToolDef{
		{
			Name: "list_tasks", Module: aiModTasks, Risk: aiRiskRead,
			Desc:       "列出当前账号可见的周期、定时或闲时任务，含触发设定及最近执行结果。input 可选 search 和 page。",
			Parameters: schObj(map[string]any{"search": schStr("任务名或命令关键词"), "page": schInt("页码，从 1 开始")}),
			Fn: func(ctx context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					Search string `json:"search"`
					Page   int    `json:"page"`
				}](input)
				if err != nil {
					return "", err
				}
				out, err := s.cron.ListTasks(ctx, p.Search, min(max(p.Page, 1), 10000), 50)
				if err != nil {
					return "", err
				}
				return toolOut(out)
			},
		},
		{
			Name: "save_task", Module: aiModTasks, Risk: aiRiskWrite,
			Desc: "新建或更新 Shell 计划任务。提供名称、命令、目标节点，以及 schedule（周期、一次性或闲时）或兼容的 cron 字段。编辑时仅发送需改动的字段并传任务 ID。",
			Parameters: schObj(map[string]any{
				"id": schInt("已有任务 ID，新建时省略"), "name": schStr("任务名"), "cron": schStr("兼容旧版的五段 Cron 表达式"),
				"command": schStr("Shell 命令"), "timeoutSecs": schInt("超时秒数，默认 300"), "enabled": schBool("启用"),
				"schedule": automationScheduleSchema(false), "node": schStr("目标节点 ID，创建时默认 local"),
			}),
			Fn: func(ctx context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					dto.CronTaskUpdateReq
					ID   uint    `json:"id"`
					Node *string `json:"node"`
				}](input)
				if err != nil {
					return "", err
				}
				p.NodeID = p.Node
				p.Type, p.Payload = nil, nil
				if p.ID > 0 {
					task, err := s.cron.UpdateTask(ctx, p.ID, p.CronTaskUpdateReq)
					if err != nil {
						return "", err
					}
					return toolOut(task)
				}
				if p.Name == nil || p.Command == nil {
					return "", scheduleBadRequest("新建任务需要名称与命令")
				}
				req := dto.CronTaskCreateReq{Name: *p.Name, Command: *p.Command, Schedule: p.Schedule, Enabled: p.Enabled}
				if p.Cron != nil {
					req.Cron = *p.Cron
				}
				if p.Node != nil {
					req.NodeID = *p.Node
				}
				if p.TimeoutSecs != nil {
					req.TimeoutSecs = *p.TimeoutSecs
				}
				task, err := s.cron.CreateTask(ctx, req)
				if err != nil {
					return "", err
				}
				return toolOut(task)
			},
		},
		{
			Name: "get_task", Module: aiModTasks, Risk: aiRiskRead,
			Desc:       "查询任务中心任务状态与日志（应用安装/源码构建/备份等异步任务的结果跟踪）。input JSON：{\"id\":任务ID}",
			Parameters: schObj(map[string]any{"id": schInt("任务 ID")}, "id"),
			Fn: func(_ context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					ID uint `json:"id"`
				}](input)
				if err != nil {
					return "", err
				}
				var row model.AppTask
				if err := s.db.First(&row, p.ID).Error; err != nil {
					return "", fmt.Errorf("任务不存在: %d", p.ID)
				}
				log := row.LogText
				if len(log) > 6000 {
					log = "…[截断]\n" + log[len(log)-6000:]
				}
				return toolOut(map[string]any{
					"id": row.ID, "type": row.Type, "title": row.Title, "ref": row.Ref,
					"status": row.Status, "error": row.Error, "createdAt": row.CreatedAt, "log": log,
				})
			},
		},
		{
			Name: "run_task", Module: aiModTasks, Risk: aiRiskWrite,
			Desc:       "立即执行一次计划任务。执行由后台调度，返回运行记录 ID。指定任务 ID，目标节点取任务定义。",
			Parameters: schObj(map[string]any{"id": schInt("计划任务 ID")}, "id"),
			Fn: func(ctx context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					ID uint `json:"id"`
				}](input)
				if err != nil {
					return "", err
				}
				row, err := s.cron.RunTaskNow(ctx, p.ID)
				if err != nil {
					return "", err
				}
				return toolOut(map[string]any{"runId": row.ID, "status": row.Status, "name": row.TaskName, "nodeId": row.NodeID})
			},
		},
		{
			Name: "delete_task", Module: aiModTasks, Risk: aiRiskDanger,
			Desc:       "删除指定计划任务，保留执行记录，操作前向用户确认。",
			Parameters: schObj(map[string]any{"id": schInt("计划任务 ID")}, "id"),
			Fn: func(ctx context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					ID uint `json:"id"`
				}](input)
				if err != nil {
					return "", err
				}
				if err := s.cron.DeleteTask(ctx, p.ID); err != nil {
					return "", err
				}
				return fmt.Sprintf("任务 %d 已删除", p.ID), nil
			},
		},
	}
}
