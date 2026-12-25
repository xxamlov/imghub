package convert

import (
	"testing"

	"img-hub/internal/ginmcp/pkg/types"
)

type explicitArgs struct {
	IDs    []uint32 `json:"ids" jsonschema:"required,description=ID列表"`
	Amount int32    `json:"amount" jsonschema:"description=金额"`
}

// TestConvertExplicitTools 验证显式 ToolSpec 能产出完整 tools/operations，
// 且不依赖 handler 源码注释。
func TestConvertExplicitTools(t *testing.T) {
	specs := []types.ToolSpec{
		{
			OperationID: "get_things",
			Description: "批量查询事物",
			Method:      "POST",
			Path:        "/v2/mcp/tools/things",
			BodyType:    explicitArgs{},
			Tags:        []string{"mcp"},
		},
	}

	tools, operations := ConvertExplicitTools(specs)
	if len(tools) != 1 {
		t.Fatalf("期望 1 个工具，实际 %d", len(tools))
	}
	tool := tools[0]
	if tool.Name != "get_things" {
		t.Errorf("工具名错误: %s", tool.Name)
	}
	if tool.Description != "批量查询事物" {
		t.Errorf("描述错误: %s", tool.Description)
	}
	if tool.InputSchema.Type != "object" {
		t.Errorf("schema type 错误: %s", tool.InputSchema.Type)
	}
	ids := tool.InputSchema.Properties["ids"]
	if ids == nil || ids.Type != "array" || ids.Description != "ID列表" {
		t.Errorf("ids schema 错误: %+v", ids)
	}
	amount := tool.InputSchema.Properties["amount"]
	if amount == nil || amount.Type != "integer" {
		t.Errorf("amount schema 错误: %+v", amount)
	}
	foundRequired := false
	for _, r := range tool.InputSchema.Required {
		if r == "ids" {
			foundRequired = true
		}
	}
	if !foundRequired {
		t.Error("ids 应标记 required")
	}
	op, ok := operations["get_things"]
	if !ok || op.Method != "POST" || op.Path != "/v2/mcp/tools/things" {
		t.Errorf("operation 映射错误: %+v ok=%v", op, ok)
	}
}

// TestConvertExplicitToolsDuplicateID 验证重复 OperationID 首个生效。
func TestConvertExplicitToolsDuplicateID(t *testing.T) {
	specs := []types.ToolSpec{
		{OperationID: "dup", Description: "first", Method: "POST", Path: "/first"},
		{OperationID: "dup", Description: "second", Method: "POST", Path: "/second"},
	}
	tools, operations := ConvertExplicitTools(specs)
	if len(tools) != 1 || tools[0].Description != "first" {
		t.Fatalf("重复 ID 应首个生效，实际 %+v", tools)
	}
	if operations["dup"].Path != "/first" {
		t.Errorf("operation 应指向首个，实际 %s", operations["dup"].Path)
	}
}
