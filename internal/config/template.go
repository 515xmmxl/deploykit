package config

import _ "embed"

// Template 是 deploykit init 生成 deploy.yaml 用的模板。
//
//go:embed templates/deploy.yaml
var Template []byte
