package builtin

func Valid(mode string) bool {
	return mode == "" || mode == "develop" || mode == "read" || mode == "plan"
}
func Allowed(mode, name string) bool {
	switch name {
	case "devops", "read", "list", "tree", "search", "skill", "git_status", "git_diff", "git_log", "plan":
		return Valid(mode)
	case "trigger", "edit", "write", "delete", "apply_patch", "mcp_call", "run_command":
		return mode == "" || mode == "develop"
	}
	return false
}
func Instructions(mode string) string {
	switch mode {
	case "read":
		return "仅分析、审查和回答，禁止更改文件、调用 MCP 或运行命令。"
	case "plan":
		return "只读规划。先调查，再输出分步实施方案、风险与验证方法。禁止修改、命令、MCP。"
	}
	return "开发模式。修改已有文件前必须先 read，优先局部修改。"
}
