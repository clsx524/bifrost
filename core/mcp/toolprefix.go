//go:build !tinygo && !wasm

package mcp

import (
	"strings"

	"github.com/maximhq/bifrost/core/schemas"
)

const (
	mcpToolPrefixKey    schemas.BifrostContextKey = "bifrost-mcp-tool-prefix"
	mcpInjectedToolsKey schemas.BifrostContextKey = "bifrost-mcp-injected-tool-names"
)

// isCodeModeToolName reports whether name is one of the four code mode meta-tools.
func isCodeModeToolName(name string) bool {
	switch name {
	case ToolTypeListToolFiles, ToolTypeReadToolFile, ToolTypeGetToolDocs, ToolTypeExecuteToolCode:
		return true
	}
	return false
}

func setContextToolPrefix(ctx *schemas.BifrostContext, prefix string) {
	if ctx == nil || prefix == "" {
		return
	}
	ctx.SetValue(mcpToolPrefixKey, prefix)
}

func contextToolPrefix(ctx *schemas.BifrostContext) string {
	if ctx == nil {
		return ""
	}
	prefix, _ := ctx.Value(mcpToolPrefixKey).(string)
	return prefix
}

// recordInjectedToolName remembers that Bifrost injected the LLM-facing name
// injected for the canonical upstream/Bifrost tool name. The map is absent when
// no prefix is configured, so unprefixed requests keep their historical behavior.
func recordInjectedToolName(ctx *schemas.BifrostContext, injected, canonical string) {
	if ctx == nil || injected == canonical {
		return
	}
	injectedTools, _ := ctx.Value(mcpInjectedToolsKey).(map[string]string)
	if injectedTools == nil {
		injectedTools = make(map[string]string)
		ctx.SetValue(mcpInjectedToolsKey, injectedTools)
	}
	injectedTools[injected] = canonical
}

func canonicalInjectedToolName(ctx *schemas.BifrostContext, name string) (string, bool) {
	if ctx == nil {
		return name, false
	}
	injectedTools, _ := ctx.Value(mcpInjectedToolsKey).(map[string]string)
	if len(injectedTools) == 0 {
		return name, false
	}
	canonical, ok := injectedTools[name]
	return canonical, ok
}

func forgetInjectedToolName(ctx *schemas.BifrostContext, canonical string) {
	if ctx == nil {
		return
	}
	injectedTools, _ := ctx.Value(mcpInjectedToolsKey).(map[string]string)
	for injected, name := range injectedTools {
		if name == canonical {
			delete(injectedTools, injected)
		}
	}
}

func toolReferenceReplacer(prefix string) *strings.Replacer {
	return strings.NewReplacer(
		ToolTypeListToolFiles, prefix+ToolTypeListToolFiles,
		ToolTypeReadToolFile, prefix+ToolTypeReadToolFile,
		ToolTypeGetToolDocs, prefix+ToolTypeGetToolDocs,
		ToolTypeExecuteToolCode, prefix+ToolTypeExecuteToolCode,
	)
}

// prefixToolReferences rewrites the code mode meta-tool names mentioned in
// model-facing text to the names injected into the request.
func prefixToolReferences(text, prefix string) string {
	if text == "" || prefix == "" {
		return text
	}
	return toolReferenceReplacer(prefix).Replace(text)
}

// prefixChatTool returns a deep copy of tool with its function name prefixed.
// Code mode meta-tools also have their descriptions rewritten so the model
// refers to the prefixed sibling tool names, not the unprefixed ones.
func prefixChatTool(tool schemas.ChatTool, prefix string) schemas.ChatTool {
	if prefix == "" || tool.Function == nil || tool.Function.Name == "" {
		return tool
	}
	originalName := tool.Function.Name
	prefixed := tool
	function := *tool.Function
	prefixed.Function = &function
	function.Name = prefix + originalName
	if !isCodeModeToolName(originalName) {
		return prefixed
	}

	replacer := toolReferenceReplacer(prefix)
	if function.Description != nil {
		description := replacer.Replace(*function.Description)
		function.Description = &description
	}
	function.Parameters = schemas.DeepCopyToolFunctionParameters(function.Parameters)
	prefixCodeModeParameters(function.Parameters, replacer)
	return prefixed
}

func prefixCodeModeParameters(parameters *schemas.ToolFunctionParameters, replacer *strings.Replacer) {
	if parameters == nil || replacer == nil {
		return
	}
	if parameters.Description != nil {
		description := replacer.Replace(*parameters.Description)
		parameters.Description = &description
	}
	prefixOrderedMapStrings(parameters.Properties, replacer)
	prefixOrderedMapStrings(parameters.Defs, replacer)
	prefixOrderedMapStrings(parameters.Definitions, replacer)
	prefixOrderedMapStrings(parameters.Items, replacer)
	if parameters.AdditionalProperties != nil {
		prefixOrderedMapStrings(parameters.AdditionalProperties.AdditionalPropertiesMap, replacer)
	}
	for i := range parameters.AnyOf {
		prefixOrderedMapStrings(&parameters.AnyOf[i], replacer)
	}
	for i := range parameters.OneOf {
		prefixOrderedMapStrings(&parameters.OneOf[i], replacer)
	}
	for i := range parameters.AllOf {
		prefixOrderedMapStrings(&parameters.AllOf[i], replacer)
	}
}

func prefixOrderedMapStrings(om *schemas.OrderedMap, replacer *strings.Replacer) {
	if om == nil || replacer == nil {
		return
	}
	for _, key := range om.Keys() {
		value, _ := om.Get(key)
		om.Set(key, prefixStringValues(value, replacer))
	}
}

func prefixStringValues(value interface{}, replacer *strings.Replacer) interface{} {
	switch typed := value.(type) {
	case string:
		return replacer.Replace(typed)
	case map[string]interface{}:
		for key, nested := range typed {
			typed[key] = prefixStringValues(nested, replacer)
		}
		return typed
	case []interface{}:
		for i, nested := range typed {
			typed[i] = prefixStringValues(nested, replacer)
		}
		return typed
	case *schemas.OrderedMap:
		prefixOrderedMapStrings(typed, replacer)
		return typed
	case schemas.OrderedMap:
		prefixOrderedMapStrings(&typed, replacer)
		return typed
	default:
		return value
	}
}
