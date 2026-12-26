package install

import (
	"os"
	"strings"
	"testing"
)

func TestContainsPath(t *testing.T) {
	sep := string(os.PathListSeparator)
	list := strings.Join([]string{"/opt/tools", "/opt/deploykit/", "C:\\Tools\\deploykit"}, sep)

	cases := []struct {
		dir  string
		want bool
	}{
		{"/opt/tools", true},
		{"/opt/deploykit", true},     // 尾部斜杠差异视为同一目录
		{`c:\tools\deploykit`, true}, // Windows 下大小写不敏感
		{"/opt/missing", false},
	}
	for _, c := range cases {
		if got := containsPath(list, c.dir); got != c.want {
			t.Fatalf("containsPath(%q) = %v，期望 %v", c.dir, got, c.want)
		}
	}
	if containsPath("", "/opt/tools") {
		t.Fatal("空 PATH 不应匹配")
	}
}
