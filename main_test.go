package main

import (
	"reflect"
	"testing"
)

func TestSplitArgs(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantFlags  []string
		wantTarget []string
	}{
		{
			name:       "选项在参数后面",
			args:       []string{"test", "--dry-run"},
			wantFlags:  []string{"--dry-run"},
			wantTarget: []string{"test"},
		},
		{
			name:       "带值选项",
			args:       []string{"--file", "deploy.yaml", "test"},
			wantFlags:  []string{"--file", "deploy.yaml"},
			wantTarget: []string{"test"},
		},
		{
			name:       "等号写法不吞下一个参数",
			args:       []string{"--file=deploy.yaml", "test"},
			wantFlags:  []string{"--file=deploy.yaml"},
			wantTarget: []string{"test"},
		},
		{
			name:       "短横线视为位置参数",
			args:       []string{"-", "test"},
			wantFlags:  nil,
			wantTarget: []string{"-", "test"},
		},
		{
			name:       "布尔选项与多目标混合",
			args:       []string{"test", "prod", "--all", "--skip-build"},
			wantFlags:  []string{"--all", "--skip-build"},
			wantTarget: []string{"test", "prod"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			flags, positional := splitArgs(c.args, valueFlags)
			if !reflect.DeepEqual(flags, c.wantFlags) {
				t.Fatalf("flags = %v，期望 %v", flags, c.wantFlags)
			}
			if !reflect.DeepEqual(positional, c.wantTarget) {
				t.Fatalf("positional = %v，期望 %v", positional, c.wantTarget)
			}
		})
	}
}
