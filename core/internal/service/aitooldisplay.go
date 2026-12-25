package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/shared/dto"
)

// Keep the display target and authorization aligned with parseToolArgs. A
// caller-supplied nodeId must not authorize a local-only or node-only tool.
func chatToolNode(def aiToolDef, args string) (string, error) {
	props, _ := def.Parameters["properties"].(map[string]any)
	if def.Module == "mcp" {
		return "", nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(unwrapArgs(args)), &fields) != nil {
		return "", nil
	}
	var id string
	for k, v := range fields {
		if !strings.EqualFold(k, "node") && !strings.EqualFold(k, "nodeId") {
			continue
		}
		if k != "node" && k != "nodeId" {
			return "", fmt.Errorf("请使用 node 指定目标节点")
		}
		var value string
		if string(v) == "null" || json.Unmarshal(v, &value) != nil {
			return "", fmt.Errorf("节点 ID 应为字符串")
		}
		if value == "" {
			continue
		}
		if k == "nodeId" && def.Name != "get_overview" && def.Name != "store_install_app" {
			return "", fmt.Errorf("请使用 node 指定目标节点")
		}
		if strings.TrimSpace(value) != value || (id != "" && id != value) {
			return "", fmt.Errorf("节点 ID 不一致")
		}
		id = value
	}
	if _, ok := props["node"]; !ok {
		if id != "" {
			return "", fmt.Errorf("该工具不支持指定节点")
		}
		return "", nil
	}
	if id == "" {
		// The detailed installed-app inventory may cover every allowed node.
		if def.Name == "list_installed_apps" && strings.TrimSpace(string(fields["metadataOnly"])) != "true" {
			return "", nil
		}
		id = "local"
	}
	return id, nil
}

func checkChatTool(ctx context.Context, def aiToolDef, args string) error {
	if def.Name == "list_nodes" {
		if caller, ok := rbac.CallerFrom(ctx); ok {
			for _, perm := range []string{rbac.ToolPerm(def.Module, def.Risk), "node:read"} {
				if !rbac.Match(caller.PermSet, perm) {
					return fmt.Errorf("当前账号权限不足（缺少 %s）", perm)
				}
			}
		}
		return nil // aiToolsSystem filters every row by the caller's NodeSet.
	}
	if _, err := chatToolNode(def, args); err != nil {
		return err
	}
	return rbac.CheckTool(ctx, def.Module, def.Risk, unwrapArgs(args))
}

func (s *AIService) chatToolStep(ctx context.Context, def aiToolDef, id, name, args string) map[string]string {
	step := map[string]string{"type": "tool", "id": id, "name": name, "module": def.Module, "risk": def.Risk, "source": maskAIText(def.Source), "detail": maskSensitive(unwrapArgs(args))}
	if node, err := chatToolNode(def, args); err == nil && node != "" && checkChatTool(ctx, def, args) == nil {
		step["nodeId"] = node
		if s.nodes != nil {
			if n, err := s.nodes.ByID(node); err == nil && n != nil {
				step["nodeName"] = maskAIText(n.Name)
			}
		}
	}
	return step
}

type aiProgressKey struct{}

func reportToolPhase(ctx context.Context, p dto.ToolProgress) {
	if report, ok := ctx.Value(aiProgressKey{}).(func(dto.ToolProgress)); ok && ctx.Err() == nil {
		report(p)
	}
}

// A preview may end mid-JSON. Build the bounded projection from the *masked*
// document before truncation. It belongs to the UI, never to the model prompt.
func aiToolView(name, masked string) any {
	if len(masked) <= toolOutputTrunc || len(masked) > aiAttachmentLimit || name == "reveal_db_credentials" {
		return nil
	}
	var data any
	if json.Unmarshal([]byte(masked), &data) != nil {
		return nil
	}
	obj, _ := data.(map[string]any)
	if name == "draft_workflow" && obj["workflowDraft"] != nil && len(masked) <= 24<<10 {
		// The editor needs exact arguments even when the generic preview is truncated.
		return obj
	}
	items, _ := obj["items"].([]any)
	if len(items) > 0 {
		// Avoid letting labels, command lines or issue logs displace measurements.
		for _, item := range items {
			row, _ := item.(map[string]any)
			for _, k := range []string{"labels", "cmdline", "issueLog", "services", "command", "params", "env", "formFields"} {
				delete(row, k)
			}
		}
		switch name {
		case "get_disk_usage", "list_images", "list_db_backups", "list_panel_backups":
			size := func(i int) float64 {
				row, _ := items[i].(map[string]any)
				if v, ok := row["size"].(float64); ok {
					return v
				}
				v, _ := row["sizeMb"].(float64)
				return v
			}
			sort.SliceStable(items, func(i, j int) bool { return size(i) > size(j) })
		case "list_certs":
			sort.SliceStable(items, func(i, j int) bool {
				a, _ := items[i].(map[string]any)
				b, _ := items[j].(map[string]any)
				return str(a, "notAfter") < str(b, "notAfter")
			})
		case "list_nodes", "list_containers", "list_services":
			bad := func(i int) bool {
				row, _ := items[i].(map[string]any)
				return row["online"] == false || (row["state"] != nil && row["state"] != "running") || (row["active"] != nil && row["active"] != "active")
			}
			sort.SliceStable(items, func(i, j int) bool { return bad(i) && !bad(j) })
		}
	}
	// Retry with fewer rows for unusually wide results, preserving totals.
	for _, limit := range []int{24, 8, 3} {
		budget := 1800
		view := projectToolValue(data, "", 0, limit, &budget)
		if b, err := json.Marshal(view); err == nil && len(b) <= 16<<10 {
			return view
		}
	}
	return nil
}

func projectToolValue(v any, key string, depth, limit int, budget *int) any {
	if depth > 5 || *budget <= 0 {
		return nil
	}
	*budget--
	switch x := v.(type) {
	case map[string]any:
		if len(x) > 256 {
			return nil
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			if len(k) <= 80 {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		out := map[string]any{}
		for _, k := range keys {
			if len(out) >= 40 || *budget <= 0 {
				break
			}
			out[k] = projectToolValue(x[k], k, depth+1, limit, budget)
		}
		return out
	case []any:
		n := limit
		if depth > 1 || key == "columns" {
			n = 12
		}
		if key == "items" && len(x) > 0 {
			if row, ok := x[0].(map[string]any); ok && row["time"] != nil && row["cpu"] != nil {
				n = 60
			}
		}
		out := make([]any, 0, min(n, len(x)))
		for _, item := range x[:min(n, len(x))] {
			if *budget <= 0 {
				break
			}
			out = append(out, projectToolValue(item, key, depth+1, limit, budget))
		}
		return out
	case string:
		if (key == "url" || key == "path") && len(x) > 1024 {
			return nil
		}
		if key == "url" || key == "path" {
			return x
		}
		switch key {
		case "content", "snippet":
			return truncText(x, 800)
		case "log", "line", "msg":
			runes := []rune(x)
			if len(runes) > 1200 {
				return "…" + string(runes[len(runes)-1200:])
			}
			return x
		}
		return truncText(x, 160)
	}
	return v
}
