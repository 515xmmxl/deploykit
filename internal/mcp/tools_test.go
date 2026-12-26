package mcp

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateKeepsShortText(t *testing.T) {
	input := "hello 世界"
	if got := truncate(input); got != input {
		t.Fatalf("短文本不应被截断: %q", got)
	}
}

func TestTruncateKeepsUTF8Boundary(t *testing.T) {
	// 中文每字 3 字节，构造远超上限的文本，确保截断点落在多字节字符中间
	input := strings.Repeat("部署日志", maxOutput)
	got := truncate(input)
	if !utf8.ValidString(got) {
		t.Fatal("截断结果应保持合法 UTF-8")
	}
	if !strings.Contains(got, "已省略") {
		t.Fatalf("应包含省略提示: %q", got[:80])
	}
	if !strings.HasPrefix(got, "部署日志") || !strings.HasSuffix(got, "部署日志") {
		t.Fatal("应保留首尾内容")
	}
}

func TestStringSliceAndBoolArg(t *testing.T) {
	if got := stringSlice("test"); len(got) != 1 || got[0] != "test" {
		t.Fatalf("单个字符串解析失败: %v", got)
	}
	if got := stringSlice([]any{"a", "", 1, "b"}); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("数组解析应过滤非字符串和空串: %v", got)
	}
	if got := stringSlice(""); got != nil {
		t.Fatalf("空字符串应返回 nil: %v", got)
	}
	if !boolArg(true) || boolArg("true") {
		t.Fatal("boolArg 只接受 bool")
	}
}
