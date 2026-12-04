package gui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Jeisson005/omni-remote-control/client-linux/internal/a11y"
	"github.com/Jeisson005/omni-remote-control/client-linux/internal/executor"
)

type GUIController struct {
	hasXdotool bool
	hasWmctrl  bool
	a11yMu     sync.Mutex
	a11y       *a11y.Client
}

// a11yClient returns the (cached) AT-SPI client, connecting on first use.
func (g *GUIController) a11yClient() (*a11y.Client, error) {
	g.a11yMu.Lock()
	defer g.a11yMu.Unlock()
	if g.a11y != nil {
		return g.a11y, nil
	}
	c, err := a11y.Connect(2 * time.Second)
	if err != nil {
		return nil, err
	}
	g.a11y = c
	return c, nil
}

func NewGUIController() *GUIController {
	_, errXdo := exec.LookPath("xdotool")
	_, errWm := exec.LookPath("wmctrl")

	return &GUIController{
		hasXdotool: errXdo == nil,
		hasWmctrl:  errWm == nil,
	}
}

func (g *GUIController) ExecuteGUIAction(action string, payload map[string]interface{}) *executor.ExecutionResult {
	display := os.Getenv("DISPLAY")
	if display == "" {
		display = ":0"
		os.Setenv("DISPLAY", display)
	}

	switch action {
	case "click", "gui_click":
		return g.handleClick(payload)
	case "move", "gui_move":
		return g.handleMove(payload)
	case "type", "gui_type":
		return g.handleType(payload)
	case "key", "gui_key":
		return g.handleKey(payload)
	case "window", "gui_window", "gui_list_windows", "list_windows":
		return g.handleWindow(payload)
	case "focus_window", "gui_focus_window":
		return g.handleFocusWindow(payload)
	case "close_window", "gui_close_window":
		return g.handleCloseWindow(payload)
	case "screenshot", "gui_screenshot":
		return g.handleScreenshot(payload)
	case "tree", "gui_tree":
		return g.handleTree(payload)
	case "click_element":
		return g.handleClickElement(payload)
	case "type_element":
		return g.handleTypeElement(payload)
	case "focus_element":
		return g.handleFocusElement(payload)
	case "double_click":
		return g.handleDoubleClick(payload)
	case "scroll":
		return g.handleScroll(payload)
	case "mouse_location":
		if !g.hasXdotool {
			return &executor.ExecutionResult{ExitCode: 1, Error: "xdotool is not installed"}
		}
		return runCmd("xdotool", "getmouselocation")
	default:
		return &executor.ExecutionResult{
			ExitCode: 1,
			Error:    fmt.Sprintf("Unknown GUI action: %s", action),
		}
	}
}

func (g *GUIController) handleClick(payload map[string]interface{}) *executor.ExecutionResult {
	if !g.hasXdotool {
		return &executor.ExecutionResult{ExitCode: 1, Error: "xdotool is not installed"}
	}

	button := 1
	if b, ok := payload["button"].(float64); ok && b > 0 {
		button = int(b)
	}

	var args []string
	x, hasX := getInt(payload, "x")
	y, hasY := getInt(payload, "y")
	if hasX && hasY {
		args = append(args, "mousemove", strconv.Itoa(x), strconv.Itoa(y))
	}

	args = append(args, "click", strconv.Itoa(button))
	return runCmd("xdotool", args...)
}

func (g *GUIController) handleDoubleClick(payload map[string]interface{}) *executor.ExecutionResult {
	if !g.hasXdotool {
		return &executor.ExecutionResult{ExitCode: 1, Error: "xdotool is not installed"}
	}
	var args []string
	x, hasX := getInt(payload, "x")
	y, hasY := getInt(payload, "y")
	if hasX && hasY {
		args = append(args, "mousemove", strconv.Itoa(x), strconv.Itoa(y))
	}
	args = append(args, "click", "--repeat", "2", "--delay", "80", "1")
	return runCmd("xdotool", args...)
}

func (g *GUIController) handleScroll(payload map[string]interface{}) *executor.ExecutionResult {
	if !g.hasXdotool {
		return &executor.ExecutionResult{ExitCode: 1, Error: "xdotool is not installed"}
	}
	button := "5" // down
	if d, _ := payload["direction"].(string); d == "up" {
		button = "4"
	}
	amount := 3
	if a, ok := getInt(payload, "amount"); ok && a > 0 && a <= 50 {
		amount = a
	}
	var args []string
	x, hasX := getInt(payload, "x")
	y, hasY := getInt(payload, "y")
	if hasX && hasY {
		args = append(args, "mousemove", strconv.Itoa(x), strconv.Itoa(y))
	}
	args = append(args, "click", "--repeat", strconv.Itoa(amount), "--delay", "40", button)
	return runCmd("xdotool", args...)
}

func (g *GUIController) handleMove(payload map[string]interface{}) *executor.ExecutionResult {
	if !g.hasXdotool {
		return &executor.ExecutionResult{ExitCode: 1, Error: "xdotool is not installed"}
	}

	x, hasX := getInt(payload, "x")
	y, hasY := getInt(payload, "y")
	if !hasX || !hasY {
		return &executor.ExecutionResult{ExitCode: 1, Error: "x and y coordinates are required"}
	}

	return runCmd("xdotool", "mousemove", strconv.Itoa(x), strconv.Itoa(y))
}

func (g *GUIController) handleType(payload map[string]interface{}) *executor.ExecutionResult {
	if !g.hasXdotool {
		return &executor.ExecutionResult{ExitCode: 1, Error: "xdotool is not installed"}
	}

	text, _ := payload["text"].(string)
	if text == "" {
		return &executor.ExecutionResult{ExitCode: 1, Error: "text parameter is required"}
	}

	delay := "12"
	if d, ok := payload["delay_ms"].(float64); ok && d > 0 {
		delay = strconv.Itoa(int(d))
	}

	return runCmd("xdotool", "type", "--delay", delay, text)
}

func (g *GUIController) handleKey(payload map[string]interface{}) *executor.ExecutionResult {
	if !g.hasXdotool {
		return &executor.ExecutionResult{ExitCode: 1, Error: "xdotool is not installed"}
	}

	key, _ := payload["key"].(string)
	if key == "" {
		return &executor.ExecutionResult{ExitCode: 1, Error: "key parameter is required"}
	}

	return runCmd("xdotool", "key", key)
}

func (g *GUIController) handleWindow(payload map[string]interface{}) *executor.ExecutionResult {
	subAction, _ := payload["sub_action"].(string)
	if subAction == "" {
		subAction = "list"
	}

	switch subAction {
	case "list":
		if g.hasWmctrl {
			return runCmd("wmctrl", "-l")
		} else if g.hasXdotool {
			return runCmd("xdotool", "search", "--onlyvisible", "--name", ".")
		}
		return &executor.ExecutionResult{ExitCode: 1, Error: "neither wmctrl nor xdotool is installed"}
	case "focus":
		return g.handleFocusWindow(payload)
	case "close":
		return g.handleCloseWindow(payload)
	default:
		return &executor.ExecutionResult{ExitCode: 1, Error: fmt.Sprintf("unknown window sub_action: %s", subAction)}
	}
}

func (g *GUIController) handleFocusWindow(payload map[string]interface{}) *executor.ExecutionResult {
	target, _ := payload["target"].(string)
	if target == "" {
		target, _ = payload["window_id"].(string)
	}
	if target == "" {
		return &executor.ExecutionResult{ExitCode: 1, Error: "window target/id is required"}
	}

	if g.hasWmctrl {
		if strings.HasPrefix(target, "0x") {
			return runCmd("wmctrl", "-i", "-a", target)
		}
		return runCmd("wmctrl", "-a", target)
	} else if g.hasXdotool {
		return runCmd("xdotool", "windowactivate", target)
	}
	return &executor.ExecutionResult{ExitCode: 1, Error: "neither wmctrl nor xdotool is installed"}
}

func (g *GUIController) handleCloseWindow(payload map[string]interface{}) *executor.ExecutionResult {
	target, _ := payload["target"].(string)
	if target == "" {
		target, _ = payload["window_id"].(string)
	}
	if target == "" {
		return &executor.ExecutionResult{ExitCode: 1, Error: "window target/id is required"}
	}

	if g.hasWmctrl {
		if strings.HasPrefix(target, "0x") {
			return runCmd("wmctrl", "-i", "-c", target)
		}
		return runCmd("wmctrl", "-c", target)
	} else if g.hasXdotool {
		return runCmd("xdotool", "windowclose", target)
	}
	return &executor.ExecutionResult{ExitCode: 1, Error: "neither wmctrl nor xdotool is installed"}
}

// handleTree returns the AT-SPI tree (roles, names, bounds, actions, text) so
// agents can act on elements instead of guessing coordinates.
func (g *GUIController) handleTree(payload map[string]interface{}) *executor.ExecutionResult {
	cl, err := g.a11yClient()
	if err != nil {
		return &executor.ExecutionResult{ExitCode: 1, Error: "AT-SPI not available on this desktop: " + err.Error()}
	}
	app, _ := payload["app"].(string)
	maxDepth, _ := getInt(payload, "max_depth")
	maxNodes, _ := getInt(payload, "max_nodes")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	nodes, apps := cl.Tree(ctx, app, maxDepth, maxNodes)
	out, err := json.Marshal(map[string]interface{}{"apps": apps, "nodes": nodes})
	if err != nil {
		return &executor.ExecutionResult{ExitCode: 1, Error: err.Error()}
	}
	return &executor.ExecutionResult{ExitCode: 0, Output: string(out)}
}

func (g *GUIController) findElement(cl *a11y.Client, payload map[string]interface{}) (*a11y.Node, error) {
	element, _ := payload["element"].(string)
	app, _ := payload["app"].(string)
	name, _ := payload["name"].(string)
	role, _ := payload["role"].(string)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return cl.Find(ctx, element, app, name, role, 8, 800)
}

// handleClickElement clicks a node: through its accessibility action when it
// has one, otherwise at the centre of the bounds the tree reports.
func (g *GUIController) handleClickElement(payload map[string]interface{}) *executor.ExecutionResult {
	cl, err := g.a11yClient()
	if err != nil {
		return &executor.ExecutionResult{ExitCode: 1, Error: "AT-SPI not available on this desktop: " + err.Error()}
	}
	node, err := g.findElement(cl, payload)
	if err != nil {
		return &executor.ExecutionResult{ExitCode: 1, Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	action, _ := payload["element_action"].(string)
	var actionErr error
	if len(node.Actions) > 0 {
		if actionErr = cl.DoAction(ctx, node.ID, action); actionErr == nil {
			return &executor.ExecutionResult{ExitCode: 0, Output: fmt.Sprintf(`{"element":%q,"via":"action"}`, node.ID)}
		}
	}
	b, berr := cl.BoundsOf(ctx, node.ID)
	if berr != nil {
		if actionErr != nil {
			return &executor.ExecutionResult{ExitCode: 1, Error: actionErr.Error()}
		}
		return &executor.ExecutionResult{ExitCode: 1, Error: berr.Error()}
	}
	x := int(b[0] + b[2]/2)
	y := int(b[1] + b[3]/2)
	if res := runCmd("xdotool", "mousemove", strconv.Itoa(x), strconv.Itoa(y), "click", "1"); res.ExitCode != 0 {
		return res
	}
	return &executor.ExecutionResult{ExitCode: 0, Output: fmt.Sprintf(`{"element":%q,"via":"coordinates","x":%d,"y":%d}`, node.ID, x, y)}
}

// handleTypeElement writes text into an editable node (EditableText).
func (g *GUIController) handleTypeElement(payload map[string]interface{}) *executor.ExecutionResult {
	cl, err := g.a11yClient()
	if err != nil {
		return &executor.ExecutionResult{ExitCode: 1, Error: "AT-SPI not available on this desktop: " + err.Error()}
	}
	node, err := g.findElement(cl, payload)
	if err != nil {
		return &executor.ExecutionResult{ExitCode: 1, Error: err.Error()}
	}
	text, _ := payload["text"].(string)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := cl.SetText(ctx, node.ID, text); err != nil {
		return &executor.ExecutionResult{ExitCode: 1, Error: err.Error()}
	}
	return &executor.ExecutionResult{ExitCode: 0, Output: fmt.Sprintf(`{"element":%q,"via":"editable-text"}`, node.ID)}
}

// handleFocusElement gives keyboard focus to a node.
func (g *GUIController) handleFocusElement(payload map[string]interface{}) *executor.ExecutionResult {
	cl, err := g.a11yClient()
	if err != nil {
		return &executor.ExecutionResult{ExitCode: 1, Error: "AT-SPI not available on this desktop: " + err.Error()}
	}
	node, err := g.findElement(cl, payload)
	if err != nil {
		return &executor.ExecutionResult{ExitCode: 1, Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := cl.Focus(ctx, node.ID); err != nil {
		return &executor.ExecutionResult{ExitCode: 1, Error: err.Error()}
	}
	return &executor.ExecutionResult{ExitCode: 0, Output: fmt.Sprintf(`{"element":%q,"via":"grab-focus"}`, node.ID)}
}

func runCmd(name string, args ...string) *executor.ExecutionResult {
	cmd := exec.Command(name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	exitCode := 0
	errMsg := ""
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
			errMsg = stderr.String()
		} else {
			exitCode = 1
			errMsg = err.Error()
		}
	}

	return &executor.ExecutionResult{
		ExitCode: exitCode,
		Output:   stdout.String(),
		Error:    errMsg,
	}
}

func getInt(payload map[string]interface{}, key string) (int, bool) {
	if val, ok := payload[key]; ok {
		switch v := val.(type) {
		case float64:
			return int(v), true
		case int:
			return v, true
		case string:
			if i, err := strconv.Atoi(v); err == nil {
				return i, true
			}
		}
	}
	return 0, false
}

// handleScreenshotTool captures with scrot or ImageMagick (bare base64 reply).
func (g *GUIController) handleScreenshotTool() *executor.ExecutionResult {
	tmpFile := fmt.Sprintf("/tmp/omni_screen_%d.png", os.Getpid())
	defer os.Remove(tmpFile)

	var cmd *exec.Cmd
	if _, err := exec.LookPath("scrot"); err == nil {
		cmd = exec.Command("scrot", "-z", "-o", tmpFile)
	} else if _, err := exec.LookPath("import"); err == nil {
		cmd = exec.Command("import", "-window", "root", tmpFile)
	} else {
		return &executor.ExecutionResult{
			ExitCode: 1,
			Error:    "neither scrot nor ImageMagick import is installed for capturing screenshot",
		}
	}

	cmd.Env = os.Environ()
	if err := cmd.Run(); err != nil {
		return &executor.ExecutionResult{
			ExitCode: 1,
			Error:    fmt.Sprintf("failed to capture screenshot: %v", err),
		}
	}

	data, err := os.ReadFile(tmpFile)
	if err != nil {
		return &executor.ExecutionResult{
			ExitCode: 1,
			Error:    fmt.Sprintf("failed to read captured screenshot: %v", err),
		}
	}

	encoded := base64.StdEncoding.EncodeToString(data)
	return &executor.ExecutionResult{
		ExitCode: 0,
		Output:   encoded,
	}
}
