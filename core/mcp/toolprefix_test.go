//go:build !tinygo && !wasm

package mcp

import (
	"context"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type prefixCatalogueCodeMode struct {
	CodeMode
}

func (p *prefixCatalogueCodeMode) IsCodeModeTool(name string) bool { return IsCodeModeTool(name) }

func (p *prefixCatalogueCodeMode) GetTools() []schemas.ChatTool {
	getDocsParams := &schemas.ToolFunctionParameters{
		Type: "object",
		Properties: schemas.NewOrderedMapFromPairs(
			schemas.KV("server", map[string]interface{}{
				"type":        "string",
				"description": "Server name as listToolFiles lists it; call readToolFile for more.",
			}),
		),
	}
	return []schemas.ChatTool{
		{Type: "function", Function: &schemas.ChatToolFunction{
			Name:        ToolTypeListToolFiles,
			Description: schemas.Ptr("List servers. Next: readToolFile, getToolDocs, executeToolCode."),
		}},
		{Type: "function", Function: &schemas.ChatToolFunction{
			Name:        ToolTypeReadToolFile,
			Description: schemas.Ptr("Read a file. Use listToolFiles first."),
		}},
		{Type: "function", Function: &schemas.ChatToolFunction{
			Name:        ToolTypeGetToolDocs,
			Description: schemas.Ptr("Get docs. Use listToolFiles and readToolFile first."),
			Parameters:  getDocsParams,
		}},
		{Type: "function", Function: &schemas.ChatToolFunction{
			Name:        ToolTypeExecuteToolCode,
			Description: schemas.Ptr("Run code. Read readToolFile first; listToolFiles is step 1."),
		}},
	}
}

func TestParseAndAddTools_PrefixesInjectedToolsWithoutShadowingCallerTools(t *testing.T) {
	t.Parallel()

	cm := &mockToolClientManager{
		tools:        []schemas.ChatTool{makeTool("test-client-echo")},
		instructions: []schemas.MCPServerInstructions{{ClientName: "test-client", Instructions: "Echo politely."}},
	}
	tm := NewToolsManager(&schemas.MCPToolManagerConfig{MaxAgentDepth: 5, ToolPrefix: "bifrost_"}, cm, nil, nil, &MockLogger{})

	req := newChatRequest()
	req.ChatRequest.Params = &schemas.ChatParameters{Tools: []schemas.ChatTool{makeTool("test-client-echo")}}
	ctx := schemas.NewBifrostContext(context.Background(), schemas.NoDeadline)
	got := tm.ParseAndAddToolsToRequest(ctx, req)

	names := toolNamesFromChatRequest(got)
	assert.Contains(t, names, "test-client-echo", "the caller's local tool must stay available")
	assert.Contains(t, names, "bifrost_test-client-echo", "Bifrost's tool must be injected under the prefix")
	assert.Equal(t, 1, countOccurrences(names, "test-client-echo"))
	assert.Equal(t, 1, countOccurrences(names, "bifrost_test-client-echo"))
	assert.Equal(t, "test-client-echo", cm.tools[0].Function.Name, "prefixed injection must not mutate discovery tools")

	responsesReq := &schemas.BifrostRequest{
		RequestType:      schemas.ResponsesRequest,
		ResponsesRequest: &schemas.BifrostResponsesRequest{},
	}
	responsesGot := tm.ParseAndAddToolsToRequest(schemas.NewBifrostContext(context.Background(), schemas.NoDeadline), responsesReq)
	assert.Contains(t, toolNamesFromResponsesRequest(responsesGot), "bifrost_test-client-echo")
}

func TestParseAndAddTools_PrefixesCodeModeToolsDescriptionsAndInstructions(t *testing.T) {
	t.Parallel()

	m := NewMCPManager(context.Background(), schemas.MCPConfig{}, newTestAccount(), nil, &MockLogger{}, nil)
	addCodeModeClient(t, m, "codey")
	m.toolsManager.SetCodeMode(&prefixCatalogueCodeMode{})
	m.toolsManager.UpdateToolPrefix("bifrost_")

	ctx := schemas.NewBifrostContext(context.Background(), schemas.NoDeadline)
	req := m.toolsManager.ParseAndAddToolsToRequest(ctx, newChatRequest())

	tools := map[string]*schemas.ChatToolFunction{}
	for _, tool := range req.ChatRequest.Params.Tools {
		if tool.Function != nil {
			tools[tool.Function.Name] = tool.Function
		}
	}
	require.Contains(t, tools, "bifrost_"+ToolTypeListToolFiles)
	require.Contains(t, tools, "bifrost_"+ToolTypeReadToolFile)
	require.Contains(t, tools, "bifrost_"+ToolTypeGetToolDocs)
	require.Contains(t, tools, "bifrost_"+ToolTypeExecuteToolCode)
	assert.NotContains(t, tools, ToolTypeListToolFiles)

	assert.Contains(t, *tools["bifrost_"+ToolTypeListToolFiles].Description, "bifrost_readToolFile")
	assert.Contains(t, *tools["bifrost_"+ToolTypeListToolFiles].Description, "bifrost_getToolDocs")
	assert.Contains(t, *tools["bifrost_"+ToolTypeListToolFiles].Description, "bifrost_executeToolCode")
	assert.NotContains(t, *tools["bifrost_"+ToolTypeListToolFiles].Description, "Next: readToolFile")

	getDocs := tools["bifrost_"+ToolTypeGetToolDocs]
	require.NotNil(t, getDocs.Parameters)
	require.NotNil(t, getDocs.Parameters.Properties)
	serverProp, ok := getDocs.Parameters.Properties.Get("server")
	require.True(t, ok)
	serverDesc, _ := serverProp.(map[string]interface{})["description"].(string)
	assert.Contains(t, serverDesc, "bifrost_listToolFiles")
	assert.Contains(t, serverDesc, "bifrost_readToolFile")

	require.NotEmpty(t, req.ChatRequest.Input)
	require.NotNil(t, req.ChatRequest.Input[0].Content)
	require.NotNil(t, req.ChatRequest.Input[0].Content.ContentStr)
	instructions := *req.ChatRequest.Input[0].Content.ContentStr
	assert.Contains(t, instructions, "bifrost_listToolFiles")
	assert.Contains(t, instructions, "bifrost_readToolFile")
	assert.Contains(t, instructions, "bifrost_executeToolCode")

	// The manager's raw listing stays unprefixed for Bifrost's own MCP server.
	rawNames := make([]string, 0)
	for _, tool := range m.GetAvailableTools(ctx) {
		if tool.Function != nil {
			rawNames = append(rawNames, tool.Function.Name)
		}
	}
	assert.Contains(t, rawNames, ToolTypeListToolFiles)
	assert.NotContains(t, rawNames, "bifrost_"+ToolTypeListToolFiles)
}

type prefixToolClientManager struct {
	*MockAutoClientManager
}

func (m *prefixToolClientManager) state() *schemas.MCPClientState {
	return &schemas.MCPClientState{
		Name: "test-client",
		ExecutionConfig: &schemas.MCPClientConfig{
			ID:                 "test-client",
			Name:               "test-client",
			ToolsToExecute:     []string{"*"},
			ToolsToAutoExecute: []string{"*"},
		},
	}
}

func (m *prefixToolClientManager) GetCallerDiscovery(context.Context, bool) CallerDiscovery {
	return CallerDiscovery{ToolsPerClient: m.GetToolPerClient(context.Background())}
}

func (m *prefixToolClientManager) GetToolPerClient(context.Context) map[string][]schemas.ChatTool {
	return map[string][]schemas.ChatTool{
		"test-client": {makeTool("test-client-weather")},
	}
}

func (m *prefixToolClientManager) GetClientByName(name string) *schemas.MCPClientState {
	if name == "test-client" {
		return m.state()
	}
	return nil
}

func (m *prefixToolClientManager) GetClientForTool(_ context.Context, toolName string) (*schemas.MCPClientState, *schemas.MCPDiscovery) {
	if toolName == "test-client-weather" {
		return m.state(), &schemas.MCPDiscovery{}
	}
	return nil, nil
}

func TestAgent_PrefixedToolsExecuteCanonicallyAndCallerToolsAreNotHijacked(t *testing.T) {
	t.Parallel()

	cm := &prefixToolClientManager{MockAutoClientManager: &MockAutoClientManager{}}
	tm := NewToolsManager(&schemas.MCPToolManagerConfig{MaxAgentDepth: 5, ToolPrefix: "bifrost_"}, cm, nil, nil, &MockLogger{})
	ctx := schemas.NewBifrostContext(context.Background(), schemas.NoDeadline)
	req := tm.ParseAndAddToolsToRequest(ctx, newChatRequest())
	require.Contains(t, toolNamesFromChatRequest(req), "bifrost_test-client-weather")

	executor := &AgentModeExecutor{logger: &MockLogger{}}

	auto, nonAuto, _, _ := executor.partitionToolCalls(ctx, req, []schemas.ChatAssistantMessageToolCall{
		partitionTestToolCall("bifrost_test-client-weather"),
	}, cm)
	require.Len(t, auto, 1)
	assert.Empty(t, nonAuto)
	assert.Equal(t, "bifrost_test-client-weather", *auto[0].Function.Name, "partition must preserve the name the model saw")

	var executedName string
	results, err := executor.executeToolCallsInParallel(ctx, auto, func(_ *schemas.BifrostContext, mcpReq *schemas.BifrostMCPRequest) (*schemas.BifrostMCPResponse, error) {
		executedName = *mcpReq.ChatAssistantMessageToolCall.Function.Name
		return &schemas.BifrostMCPResponse{ChatMessage: &schemas.ChatMessage{Role: schemas.ChatMessageRoleTool}}, nil
	})
	require.Nil(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "test-client-weather", executedName, "execution must receive the canonical name")

	// An unprefixed call is the caller's local tool even when Bifrost has a tool
	// with that canonical name; prefix mode only claims names Bifrost injected.
	auto, nonAuto, _, _ = executor.partitionToolCalls(ctx, req, []schemas.ChatAssistantMessageToolCall{
		partitionTestToolCall("test-client-weather"),
	}, cm)
	assert.Empty(t, auto)
	require.Len(t, nonAuto, 1)
	assert.Equal(t, "test-client-weather", *nonAuto[0].Function.Name)

	// Code mode tools follow the same rule.
	recordInjectedToolName(ctx, "bifrost_listToolFiles", ToolTypeListToolFiles)
	auto, nonAuto, _, _ = executor.partitionToolCalls(ctx, req, []schemas.ChatAssistantMessageToolCall{
		partitionTestToolCall("bifrost_listToolFiles"),
	}, cm)
	assert.Len(t, auto, 1)
	assert.Empty(t, nonAuto)
	auto, nonAuto, _, _ = executor.partitionToolCalls(ctx, req, []schemas.ChatAssistantMessageToolCall{
		partitionTestToolCall(ToolTypeListToolFiles),
	}, cm)
	assert.Empty(t, auto)
	assert.Len(t, nonAuto, 1)

	// Streaming's fast-path decision must agree about which names are Bifrost's.
	assert.True(t, tm.hasAutoExecutableTools(ctx, streamRelayRequest("bifrost_test-client-weather")))
	assert.False(t, tm.hasAutoExecutableTools(ctx, streamRelayRequest("test-client-weather")))
}

func TestDropStaleConnectTools_UsesPrefixedNames(t *testing.T) {
	t.Parallel()

	ctx := schemas.NewBifrostContext(context.Background(), schemas.NoDeadline)
	setContextToolPrefix(ctx, "bifrost_")
	ctx.SetValue(addedConnectToolsKey, []string{"client-connect"})
	recordInjectedToolName(ctx, "bifrost_client-connect", "client-connect")

	req := newChatRequest()
	req.ChatRequest.Params = &schemas.ChatParameters{Tools: []schemas.ChatTool{
		makeTool("bifrost_client-connect"),
		makeTool("caller-tool"),
	}}
	dropStaleConnectTools(ctx, req, nil)

	names := toolNamesFromChatRequest(req)
	assert.Equal(t, []string{"caller-tool"}, names)
	_, ok := canonicalInjectedToolName(ctx, "bifrost_client-connect")
	assert.False(t, ok)
}

func TestCodeModeCallHint_UsesPrefix(t *testing.T) {
	t.Parallel()

	servers := []codeModeServer{{
		name:  "tavily",
		tools: []schemas.ChatTool{makeTool("tavily-tavily_search")},
	}}
	assert.Contains(t, codeModeCallHint("ListToolFiles", servers, "bifrost_"), "call bifrost_listToolFiles instead")
	assert.Contains(t, codeModeCallHint("listToolFiles", servers, "bifrost_"), "call bifrost_listToolFiles instead")
	hint := codeModeCallHint("tavily", servers, "bifrost_")
	assert.Contains(t, hint, "bifrost_listToolFiles")
	assert.Contains(t, hint, "bifrost_readToolFile")
	assert.Contains(t, hint, "bifrost_executeToolCode")
}
