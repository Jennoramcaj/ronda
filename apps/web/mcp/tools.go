package mcp

import sdk "github.com/modelcontextprotocol/go-sdk/mcp"

func addTools(server *sdk.Server) {
	addProjectTools(server)
	addIssueTools(server)
	addPerformanceTools(server)
	addLogTools(server)
}
