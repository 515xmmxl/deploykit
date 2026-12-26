// Package mcp 实现一个最小的 MCP（Model Context Protocol）stdio server，
// 让支持 MCP 的 agent 直接调用 deploykit 的部署能力。
// 只依赖标准库：MCP 的 stdio 传输就是「一行一条 JSON-RPC 2.0 消息」。
package mcp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// defaultProtocolVersion 是服务端默认声明的 MCP 版本；
// 客户端请求了别的版本时原样回显，避免版本协商把连接掐断。
const defaultProtocolVersion = "2025-06-18"

// request 是客户端发来的 JSON-RPC 2.0 消息（请求或通知）。
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve 在 stdin/stdout 上跑 JSON-RPC 循环，直到客户端关闭 stdin。
// stdout 只能输出协议消息，日志一律走 stderr，否则会破坏握手。
func Serve(file, version string) error {
	if version == "" {
		version = "dev"
	}
	ex := &executor{file: file, version: version}
	in := bufio.NewReader(os.Stdin)
	out := bufio.NewWriter(os.Stdout)

	for {
		line, readErr := in.ReadBytes('\n')
		if len(line) > 0 {
			if resp := handle(ex, line); resp != nil {
				data, err := json.Marshal(resp)
				if err != nil {
					return err
				}
				if _, err := out.Write(append(data, '\n')); err != nil {
					return err
				}
				// 立即 flush，客户端通常按消息同步等待响应
				if err := out.Flush(); err != nil {
					return err
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

// handle 处理单条消息；返回 nil 表示不需要响应（通知）。
func handle(ex *executor, raw []byte) *response {
	var req request
	if err := json.Unmarshal(raw, &req); err != nil {
		return errorResponse(nil, -32700, "解析请求失败: "+err.Error())
	}
	// 通知（如 notifications/initialized）没有 id，按规范不返回任何响应
	if len(req.ID) == 0 {
		return nil
	}

	switch req.Method {
	case "initialize":
		return resultResponse(req.ID, ex.initialize(req.Params))
	case "ping":
		// 用空结构体而不是空 map：map 会被 omitempty 省略掉 result 字段
		return resultResponse(req.ID, struct{}{})
	case "tools/list":
		return resultResponse(req.ID, map[string]any{"tools": toolSpecs})
	case "tools/call":
		result, rpcErr := ex.callTool(req.Params)
		if rpcErr != nil {
			return errorResponse(req.ID, rpcErr.Code, rpcErr.Message)
		}
		return resultResponse(req.ID, result)
	default:
		return errorResponse(req.ID, -32601, "不支持的方法: "+req.Method)
	}
}

// initialize 完成握手：回显客户端协议版本，声明只提供 tools 能力。
func (ex *executor) initialize(raw json.RawMessage) map[string]any {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
		ClientInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"clientInfo"`
	}
	_ = json.Unmarshal(raw, &params)

	version := params.ProtocolVersion
	if version == "" {
		version = defaultProtocolVersion
	}
	fmt.Fprintf(os.Stderr, "deploykit mcp: 客户端 %s %s 已连接（协议 %s）\n",
		params.ClientInfo.Name, params.ClientInfo.Version, version)

	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": "deploykit", "version": ex.version},
	}
}

// callTool 把 tools/call 参数转给具体工具；未知工具按协议错误返回。
func (ex *executor) callTool(raw json.RawMessage) (map[string]any, *rpcError) {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, &rpcError{Code: -32602, Message: "参数解析失败: " + err.Error()}
	}

	text, isError, known := ex.runTool(params.Name, params.Arguments)
	if !known {
		return nil, &rpcError{Code: -32602, Message: "未知工具: " + params.Name}
	}
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}, nil
}

func resultResponse(id json.RawMessage, result any) *response {
	return &response{JSONRPC: "2.0", ID: id, Result: result}
}

func errorResponse(id json.RawMessage, code int, message string) *response {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message}}
}
