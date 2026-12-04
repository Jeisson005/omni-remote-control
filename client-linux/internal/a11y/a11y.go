// Package a11y reads and drives the Linux desktop's accessibility tree (AT-SPI
// over D-Bus), so agents can find and act on UI elements by role/name instead
// of clicking coordinates from screenshots.
package a11y

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	ifaceAccessible   = "org.a11y.atspi.Accessible"
	ifaceComponent    = "org.a11y.atspi.Component"
	ifaceAction       = "org.a11y.atspi.Action"
	ifaceText         = "org.a11y.atspi.Text"
	ifaceEditableText = "org.a11y.atspi.EditableText"
	rootPath          = dbus.ObjectPath("/org/a11y/atspi/accessible/root")
	registryName      = "org.a11y.atspi.Registry"
	coordScreen       = uint32(0)
	callTimeout       = 800 * time.Millisecond
	maxTextNodes      = 120 // nodes whose text we read (keeps trees small and fast)
)

// Node is one element of the accessibility tree, JSON-ready for agents.
type Node struct {
	ID          string   `json:"id"` // "bus|path" — pass it back to act on the node
	App         string   `json:"app"`
	Role        string   `json:"role,omitempty"`
	Name        string   `json:"name,omitempty"`
	Description string   `json:"description,omitempty"`
	Bounds      []int32  `json:"bounds,omitempty"` // x, y, w, h in screen coordinates
	Actions     []string `json:"actions,omitempty"`
	Text        string   `json:"text,omitempty"`
}

type ref struct {
	Bus  string
	Path dbus.ObjectPath
}

// Client talks to the AT-SPI bus (started on demand by at-spi-bus-launcher).
type Client struct {
	conn *dbus.Conn
}

// Connect resolves the accessibility bus from the session bus and connects.
func Connect(timeout time.Duration) (*Client, error) {
	session, err := dbus.SessionBus()
	if err != nil {
		return nil, fmt.Errorf("session bus: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var addr string
	obj := session.Object("org.a11y.Bus", "/org/a11y/bus")
	if err := obj.CallWithContext(ctx, "org.a11y.Bus.GetAddress", 0).Store(&addr); err != nil {
		return nil, fmt.Errorf("accessibility bus: %w", err)
	}
	conn, err := dbus.Dial(addr)
	if err != nil {
		return nil, fmt.Errorf("dial accessibility bus: %w", err)
	}
	if err := conn.Auth(nil); err != nil {
		conn.Close()
		return nil, fmt.Errorf("auth: %w", err)
	}
	if err := conn.Hello(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("hello: %w", err)
	}
	return &Client{conn: conn}, nil
}

func (c *Client) Close() {
	if c != nil && c.conn != nil {
		c.conn.Close()
	}
}

// Available reports whether a tree can be read at all (used for capabilities).
func Available() bool {
	cl, err := Connect(time.Second)
	if err != nil {
		return false
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	apps, err := cl.children(ctx, ref{registryName, rootPath})
	return err == nil && len(apps) > 0
}

func (c *Client) call(ctx context.Context, r ref, iface, method string, args ...any) *dbus.Call {
	obj := c.conn.Object(r.Bus, r.Path)
	return obj.CallWithContext(ctx, iface+"."+method, 0, args...)
}

func (c *Client) name(ctx context.Context, r ref) string {
	var s string
	if err := c.call(ctx, r, "org.freedesktop.DBus.Properties", "Get", ifaceAccessible, "Name").Store(&s); err != nil {
		_ = err
		return ""
	}
	return s
}

func (c *Client) description(ctx context.Context, r ref) string {
	var s string
	if err := c.call(ctx, r, "org.freedesktop.DBus.Properties", "Get", ifaceAccessible, "Description").Store(&s); err != nil {
		return ""
	}
	return s
}

func (c *Client) role(ctx context.Context, r ref) string {
	var s string
	if err := c.call(ctx, r, ifaceAccessible, "GetRoleName").Store(&s); err != nil {
		return ""
	}
	return s
}

func (c *Client) interfaces(ctx context.Context, r ref) []string {
	var list []string
	if err := c.call(ctx, r, ifaceAccessible, "GetInterfaces").Store(&list); err != nil {
		return nil
	}
	return list
}

func has(list []string, item string) bool {
	for _, v := range list {
		if v == item {
			return true
		}
	}
	return false
}

func (c *Client) children(ctx context.Context, r ref) ([]ref, error) {
	var kids []struct {
		Bus  string
		Path dbus.ObjectPath
	}
	if err := c.call(ctx, r, ifaceAccessible, "GetChildren").Store(&kids); err != nil {
		return nil, err
	}
	out := make([]ref, 0, len(kids))
	for _, k := range kids {
		out = append(out, ref{k.Bus, k.Path})
	}
	return out, nil
}

func (c *Client) bounds(ctx context.Context, r ref) []int32 {
	var ext struct{ X, Y, W, H int32 }
	if err := c.call(ctx, r, ifaceComponent, "GetExtents", coordScreen).Store(&ext); err != nil {
		return nil
	}
	if ext.W <= 0 || ext.H <= 0 {
		return nil
	}
	return []int32{ext.X, ext.Y, ext.W, ext.H}
}

func (c *Client) actions(ctx context.Context, r ref) []string {
	var list []struct{ Name, Description, Key string }
	if err := c.call(ctx, r, ifaceAction, "GetActions").Store(&list); err != nil {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, a.Name)
	}
	return out
}

func (c *Client) text(ctx context.Context, r ref) string {
	var s string
	if err := c.call(ctx, r, ifaceText, "GetText", int32(0), int32(200)).Store(&s); err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

// Apps lists the applications currently exposing an accessibility tree.
func (c *Client) Apps(ctx context.Context) []string {
	kids, err := c.children(ctx, ref{registryName, rootPath})
	if err != nil {
		return nil
	}
	var names []string
	for _, k := range kids {
		if n := c.name(ctx, k); n != "" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

// Tree walks the applications (optionally only the one whose name contains
// appFilter) and returns flat nodes plus the list of apps visited.
func (c *Client) Tree(ctx context.Context, appFilter string, maxDepth, maxNodes int) ([]Node, []string) {
	if maxDepth <= 0 {
		maxDepth = 6
	}
	if maxNodes <= 0 || maxNodes > 2000 {
		maxNodes = 400
	}
	filter := strings.ToLower(strings.TrimSpace(appFilter))
	roots, err := c.children(ctx, ref{registryName, rootPath})
	if err != nil {
		return nil, nil
	}
	var nodes []Node
	var apps []string
	textBudget := maxTextNodes
	for _, app := range roots {
		name := c.name(ctx, app)
		if name == "" {
			continue
		}
		if filter != "" && !strings.Contains(strings.ToLower(name), filter) {
			continue
		}
		apps = append(apps, name)
		type item struct {
			r     ref
			depth int
		}
		queue := []item{{app, 0}}
		for len(queue) > 0 && len(nodes) < maxNodes {
			it := queue[0]
			queue = queue[1:]
			ctxCall, cancel := context.WithTimeout(ctx, callTimeout)
			node := Node{ID: fmt.Sprintf("%s|%s", it.r.Bus, it.r.Path), App: name}
			node.Role = c.role(ctxCall, it.r)
			node.Name = c.name(ctxCall, it.r)
			node.Description = c.description(ctxCall, it.r)
			ifaces := c.interfaces(ctxCall, it.r)
			if has(ifaces, ifaceComponent) {
				node.Bounds = c.bounds(ctxCall, it.r)
			}
			if has(ifaces, ifaceAction) {
				node.Actions = c.actions(ctxCall, it.r)
			}
			if has(ifaces, ifaceText) && textBudget > 0 && (node.Name == "" || node.Role == "text" || node.Role == "entry" || node.Role == "paragraph" || node.Role == "label") {
				node.Text = c.text(ctxCall, it.r)
				if node.Text != "" {
					textBudget--
				}
			}
			cancel()
			if node.Role != "" || node.Name != "" || node.Text != "" || len(node.Actions) > 0 {
				nodes = append(nodes, node)
			}
			if it.depth < maxDepth && len(nodes) < maxNodes {
				ctxKids, cancelKids := context.WithTimeout(ctx, callTimeout)
				kids, err := c.children(ctxKids, it.r)
				cancelKids()
				if err == nil {
					for _, k := range kids {
						queue = append(queue, item{k, it.depth + 1})
					}
				}
			}
		}
	}
	return nodes, apps
}

func parseID(id string) (ref, error) {
	parts := strings.SplitN(id, "|", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return ref{}, errors.New("element id must look like 'bus|/object/path'")
	}
	return ref{parts[0], dbus.ObjectPath(parts[1])}, nil
}

// Find resolves a node from the tree by id, or by name/role (first match).
func (c *Client) Find(ctx context.Context, element, app, name, role string, maxDepth, maxNodes int) (*Node, error) {
	if element != "" {
		r, err := parseID(element)
		if err != nil {
			return nil, err
		}
		ctxCall, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		n := &Node{ID: element, Role: c.role(ctxCall, r), Name: c.name(ctxCall, r), Bounds: c.bounds(ctxCall, r)}
		if has(c.interfaces(ctxCall, r), ifaceAction) {
			n.Actions = c.actions(ctxCall, r)
		}
		return n, nil
	}
	if name == "" && role == "" {
		return nil, errors.New("give an element id, or a name/role to find")
	}
	nodes, _ := c.Tree(ctx, app, maxDepth, maxNodes)
	for i := range nodes {
		n := nodes[i]
		if name != "" && !strings.Contains(strings.ToLower(n.Name), strings.ToLower(name)) &&
			!strings.Contains(strings.ToLower(n.Text), strings.ToLower(name)) {
			continue
		}
		if role != "" && !strings.Contains(strings.ToLower(n.Role), strings.ToLower(role)) {
			continue
		}
		return &n, nil
	}
	return nil, fmt.Errorf("no element matching name=%q role=%q in app %q", name, role, app)
}

// DoAction runs the named action on the node (or the first click-like one).
func (c *Client) DoAction(ctx context.Context, element, action string) error {
	r, err := parseID(element)
	if err != nil {
		return err
	}
	var list []struct{ Name, Description, Key string }
	if err := c.call(ctx, r, ifaceAction, "GetActions").Store(&list); err != nil {
		return fmt.Errorf("element has no actions: %w", err)
	}
	if len(list) == 0 {
		return errors.New("element has no actions")
	}
	idx := -1
	want := strings.ToLower(strings.TrimSpace(action))
	if want != "" {
		for i, a := range list {
			if strings.Contains(strings.ToLower(a.Name), want) {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("action %q not found (available: %v)", action, actionNames(list))
		}
	} else {
		for _, pref := range []string{"click", "press", "activate", "toggle", "default"} {
			for i, a := range list {
				if strings.Contains(strings.ToLower(a.Name), pref) {
					idx = i
					break
				}
			}
			if idx >= 0 {
				break
			}
		}
		if idx < 0 {
			idx = 0
		}
	}
	var ok bool
	if err := c.call(ctx, r, ifaceAction, "DoAction", int32(idx)).Store(&ok); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("action %q was refused", list[idx].Name)
	}
	return nil
}

func actionNames(list []struct{ Name, Description, Key string }) []string {
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, a.Name)
	}
	return out
}

// SetText replaces the content of an editable element.
func (c *Client) SetText(ctx context.Context, element, text string) error {
	r, err := parseID(element)
	if err != nil {
		return err
	}
	var ok bool
	if err := c.call(ctx, r, ifaceEditableText, "SetTextContents", text).Store(&ok); err != nil {
		return fmt.Errorf("element is not editable: %w", err)
	}
	if !ok {
		return errors.New("the element refused the text")
	}
	return nil
}

// Focus gives keyboard focus to an element.
func (c *Client) Focus(ctx context.Context, element string) error {
	r, err := parseID(element)
	if err != nil {
		return err
	}
	return c.call(ctx, r, ifaceComponent, "GrabFocus").Err
}

// BoundsOf returns x, y, w, h of the element (for coordinate fallbacks).
func (c *Client) BoundsOf(ctx context.Context, element string) ([]int32, error) {
	r, err := parseID(element)
	if err != nil {
		return nil, err
	}
	b := c.bounds(ctx, r)
	if b == nil {
		return nil, errors.New("element has no visible bounds")
	}
	return b, nil
}
