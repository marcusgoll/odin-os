package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type StdioServer struct {
	apiKey  string
	apiBase string
	client  *http.Client
}

func NewStdioServer(apiKey, apiBase string) *StdioServer {
	return &StdioServer{
		apiKey:  apiKey,
		apiBase: apiBase,
		client:  &http.Client{Timeout: 30 * time.Second},
	}
}

func (s *StdioServer) Run(stdin io.Reader, stdout io.Writer) error {
	scanner := bufio.NewScanner(stdin)
	for scanner.Scan() {
		if err := s.handleLine(scanner.Bytes(), stdout); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (s *StdioServer) RunOnce(stdin io.Reader, stdout io.Writer) error {
	scanner := bufio.NewScanner(stdin)
	if !scanner.Scan() {
		return fmt.Errorf("no input")
	}
	return s.handleLine(scanner.Bytes(), stdout)
}

func (s *StdioServer) handleLine(line []byte, stdout io.Writer) error {
	var req JSONRPCRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return s.writeError(stdout, nil, -32700, "Parse error")
	}

	var result interface{}
	var err error

	switch req.Method {
	case "initialize":
		result = map[string]string{"protocolVersion": "2024-11-05"}
	case "tools/list":
		result = s.listTools()
	case "tools/call":
		result, err = s.callTool(req.Params)
	default:
		return s.writeError(stdout, req.ID, -32601, "Method not found")
	}

	if err != nil {
		return s.writeError(stdout, req.ID, -32603, err.Error())
	}

	resp := JSONRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
	data, _ := json.Marshal(resp)
	_, err = fmt.Fprintln(stdout, string(data))
	return err
}

func (s *StdioServer) listTools() map[string]interface{} {
	tools := []map[string]interface{}{
		toolDef("browser_navigate", "Navigate to a URL", map[string]interface{}{
			"url":    map[string]string{"type": "string", "description": "URL to navigate to"},
			"target": map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
		}),
		toolDef("browser_screenshot", "Take a screenshot", map[string]interface{}{
			"target":   map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
			"fullPage": map[string]string{"type": "boolean", "default": "false"},
		}),
		toolDef("browser_click", "Click an element", map[string]interface{}{
			"selector": map[string]string{"type": "string"},
			"target":   map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
		}),
		toolDef("browser_type", "Type text into an input", map[string]interface{}{
			"selector": map[string]string{"type": "string"},
			"text":     map[string]string{"type": "string"},
			"target":   map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
		}),
		toolDef("browser_extract", "Extract data from the page", map[string]interface{}{
			"query":  map[string]string{"type": "string"},
			"target": map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
		}),
		toolDef("browser_get_dom", "Get the page DOM", map[string]interface{}{
			"target": map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
		}),
		toolDef("browser_execute_task", "Execute a high-level browser task", map[string]interface{}{
			"intent": map[string]string{"type": "string"},
			"url":    map[string]string{"type": "string"},
			"target": map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
		}),
	}
	return map[string]interface{}{"tools": tools}
}

func toolDef(name, description string, params map[string]interface{}) map[string]interface{} {
	schema := map[string]interface{}{
		"type":       "object",
		"properties": params,
		"required":   requiredKeys(params),
	}
	return map[string]interface{}{
		"name":        name,
		"description": description,
		"inputSchema": schema,
	}
}

func requiredKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func (s *StdioServer) callTool(params map[string]interface{}) (interface{}, error) {
	name := params["name"].(string)
	args := params["arguments"].(map[string]interface{})

	target := "remote"
	if t, ok := args["target"].(string); ok && t != "" {
		target = t
	}

	intent := name
	if i, ok := args["intent"].(string); ok && i != "" {
		intent = i
	}

	reqBody := map[string]interface{}{
		"type":   "browser",
		"target": target,
		"intent": intent,
	}
	if url, ok := args["url"].(string); ok {
		reqBody["url"] = url
	}
	if selector, ok := args["selector"].(string); ok {
		reqBody["selector"] = selector
	}
	if text, ok := args["text"].(string); ok {
		reqBody["text"] = text
	}
	if query, ok := args["query"].(string); ok {
		reqBody["query"] = query
	}
	if fullPage, ok := args["fullPage"].(bool); ok {
		reqBody["fullPage"] = fullPage
	}

	data, _ := json.Marshal(reqBody)
	req, _ := http.NewRequest("POST", s.apiBase+"/api/v1/tasks", bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.apiKey)

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("browser task failed (%d): %s", resp.StatusCode, string(body))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("invalid response: %s", string(body))
	}

	// Format a concise text summary for the LLM
	text := formatBrowserResponse(result)
	return map[string]interface{}{"content": []map[string]string{{"type": "text", "text": text}}}, nil
}

func formatBrowserResponse(result map[string]interface{}) string {
	status, _ := result["status"].(string)
	adapterKind, _ := result["adapter_kind"].(string)
	summary, _ := result["extracted_text_summary"].(string)
	visited, _ := result["visited_urls"].([]interface{})
	screenshots, _ := result["screenshots"].([]interface{})
	var urls []string
	for _, u := range visited {
		if s, ok := u.(string); ok {
			urls = append(urls, s)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Browser task %s via %s", status, adapterKind)
	if len(urls) > 0 {
		fmt.Fprintf(&b, "\nVisited: %s", strings.Join(urls, ", "))
	}
	if len(screenshots) > 0 {
		fmt.Fprintf(&b, "\nScreenshot captured (%d image(s))", len(screenshots))
	}
	if summary != "" {
		fmt.Fprintf(&b, "\n%s", summary)
	}
	return b.String()
}

func (s *StdioServer) writeError(w io.Writer, id interface{}, code int, message string) error {
	resp := JSONRPCResponse{JSONRPC: "2.0", ID: id, Error: &JSONRPCError{Code: code, Message: message}}
	data, _ := json.Marshal(resp)
	_, err := fmt.Fprintln(w, string(data))
	return err
}

type JSONRPCRequest struct {
	JSONRPC string                 `json:"jsonrpc"`
	ID      interface{}            `json:"id"`
	Method  string                 `json:"method"`
	Params  map[string]interface{} `json:"params"`
}

type JSONRPCResponse struct {
	JSONRPC string        `json:"jsonrpc"`
	ID      interface{}   `json:"id,omitempty"`
	Result  interface{}   `json:"result,omitempty"`
	Error   *JSONRPCError `json:"error,omitempty"`
}

type JSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}
