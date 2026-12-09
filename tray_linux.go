//go:build linux

package main

// The top-panel chip: one StatusNotifierItem, the tray protocol GNOME's
// AppIndicator extension, KDE and most Wayland bars draw in their top panel
// (the same shape as SessionLights' items). A left click calls Activate.
// There is deliberately no menu: GNOME's host sends no right-click to the
// app (it only shows a menu), and once an item has a menu a single left
// click opens that menu instead of calling Activate.

import (
	"log"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const (
	sniIface     = "org.kde.StatusNotifierItem"
	watcherName  = "org.kde.StatusNotifierWatcher"
	watcherPath  = "/StatusNotifierWatcher"
	watcherIface = "org.kde.StatusNotifierWatcher"
)

// pixmap is SNI's (width, height, ARGB32 bytes).
type pixmap struct {
	W, H int32
	Data []byte
}

// toolTip is SNI's (icon name, icon pixmaps, title, body).
type toolTip struct {
	Icon   string
	Pixmap []pixmap
	Title  string
	Body   string
}

type trayItem struct {
	conn  *dbus.Conn
	path  dbus.ObjectPath
	props *prop.Properties

	mu       sync.Mutex
	iconFile string
	title    string
}

type sniMethods struct{ onActivate func() }

func (m sniMethods) Activate(x, y int32) *dbus.Error {
	if m.onActivate != nil {
		go m.onActivate()
	}
	return nil
}
func (sniMethods) SecondaryActivate(x, y int32) *dbus.Error { return nil }
func (sniMethods) ContextMenu(x, y int32) *dbus.Error       { return nil }
func (sniMethods) Scroll(d int32, o string) *dbus.Error     { return nil }

const sniIntrospect = `<interface name="org.kde.StatusNotifierItem">
<property name="Category" type="s" access="read"/>
<property name="Id" type="s" access="read"/>
<property name="Title" type="s" access="read"/>
<property name="Status" type="s" access="read"/>
<property name="WindowId" type="i" access="read"/>
<property name="IconName" type="s" access="read"/>
<property name="IconPixmap" type="a(iiay)" access="read"/>
<property name="ItemIsMenu" type="b" access="read"/>
<property name="Menu" type="o" access="read"/>
<property name="IconThemePath" type="s" access="read"/>
<property name="OverlayIconName" type="s" access="read"/>
<property name="OverlayIconPixmap" type="a(iiay)" access="read"/>
<property name="AttentionIconName" type="s" access="read"/>
<property name="AttentionIconPixmap" type="a(iiay)" access="read"/>
<property name="AttentionMovieName" type="s" access="read"/>
<property name="IconAccessibleDesc" type="s" access="read"/>
<property name="AttentionAccessibleDesc" type="s" access="read"/>
<property name="ToolTip" type="(sa(iiay)ss)" access="read"/>
<property name="XAyatanaLabel" type="s" access="read"/>
<property name="XAyatanaLabelGuide" type="s" access="read"/>
<property name="XAyatanaOrderingIndex" type="u" access="read"/>
<method name="Activate"><arg name="x" type="i" direction="in"/><arg name="y" type="i" direction="in"/></method>
<method name="SecondaryActivate"><arg name="x" type="i" direction="in"/><arg name="y" type="i" direction="in"/></method>
<method name="ContextMenu"><arg name="x" type="i" direction="in"/><arg name="y" type="i" direction="in"/></method>
<method name="Scroll"><arg name="delta" type="i" direction="in"/><arg name="orientation" type="s" direction="in"/></method>
<signal name="NewTitle"/>
<signal name="NewIcon"/>
<signal name="NewToolTip"/>
<signal name="NewStatus"><arg name="status" type="s"/></signal>
</interface>`

// newTrayItem exports the item at path.
func newTrayItem(conn *dbus.Conn, path dbus.ObjectPath, id string, onActivate func()) (*trayItem, error) {
	t := &trayItem{conn: conn, path: path}
	if err := conn.Export(sniMethods{onActivate: onActivate}, path, sniIface); err != nil {
		return nil, err
	}
	str := func(v string) *prop.Prop { return &prop.Prop{Value: v, Emit: prop.EmitFalse} }
	props, err := prop.Export(conn, path, prop.Map{sniIface: {
		"Category":   str("ApplicationStatus"),
		"Id":         str(id),
		"Title":      str("BranchBar"),
		"Status":     str("Active"),
		"WindowId":   {Value: int32(0), Emit: prop.EmitFalse},
		"IconName":   str(""),
		"IconPixmap": {Value: []pixmap{}, Emit: prop.EmitFalse},
		"ItemIsMenu": {Value: false, Emit: prop.EmitFalse},
		// GNOME's AppIndicator host requires Menu; this value means "none".
		"Menu":                    {Value: dbus.ObjectPath("/NO_DBUSMENU"), Emit: prop.EmitFalse},
		"IconThemePath":           str(""),
		"OverlayIconName":         str(""),
		"OverlayIconPixmap":       {Value: []pixmap{}, Emit: prop.EmitFalse},
		"AttentionIconName":       str(""),
		"AttentionIconPixmap":     {Value: []pixmap{}, Emit: prop.EmitFalse},
		"AttentionMovieName":      str(""),
		"IconAccessibleDesc":      str("BranchBar"),
		"AttentionAccessibleDesc": str(""),
		"ToolTip":                 {Value: toolTip{Pixmap: []pixmap{}, Title: "BranchBar"}, Emit: prop.EmitFalse},
		"XAyatanaLabel":           str(""),
		"XAyatanaLabelGuide":      str(""),
		"XAyatanaOrderingIndex":   {Value: uint32(0), Emit: prop.EmitFalse},
	}})
	if err != nil {
		return nil, err
	}
	t.props = props
	if err := exportIntrospect(conn, path, sniIntrospect); err != nil {
		return nil, err
	}
	return t, nil
}

// exportIntrospect publishes path's introspection with iface's XML added:
// introspect.Node has no raw-XML slot.
func exportIntrospect(conn *dbus.Conn, path dbus.ObjectPath, iface string) error {
	node := &introspect.Node{Name: string(path), Interfaces: []introspect.Interface{
		introspect.IntrospectData, prop.IntrospectData,
	}}
	raw := string(introspect.NewIntrospectable(node))
	raw = raw[:len(raw)-len("</node>")] + iface + "</node>"
	return conn.Export(introspect.Introspectable(raw), path, "org.freedesktop.DBus.Introspectable")
}

// register announces the item to the watcher; again whenever the watcher
// restarts (the shell reloaded, the extension was toggled).
func (t *trayItem) register() error {
	return t.conn.Object(watcherName, watcherPath).Call(watcherIface+".RegisterStatusNotifierItem", 0, string(t.path)).Err
}

// SetIconFile points the item at a PNG by absolute path. GNOME's host draws a
// file at least 1.5x as wide as tall at its true size. The path must change
// with the content: the host caches by name.
func (t *trayItem) SetIconFile(path string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.iconFile == path {
		return
	}
	t.iconFile = path
	t.props.SetMust(sniIface, "IconName", path)
	t.emit(sniIface, "NewIcon")
}

// SetTitle is the item's accessible name and hover text.
func (t *trayItem) SetTitle(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.title == s {
		return
	}
	t.title = s
	t.props.SetMust(sniIface, "Title", s)
	t.props.SetMust(sniIface, "ToolTip", toolTip{Pixmap: []pixmap{}, Title: s})
	t.props.SetMust(sniIface, "IconAccessibleDesc", s)
	t.emit(sniIface, "NewTitle")
	t.emit(sniIface, "NewToolTip")
}

func (t *trayItem) emit(iface, sig string, args ...any) {
	if err := t.conn.Emit(t.path, iface+"."+sig, args...); err != nil {
		log.Printf("emit %s %s: %v", t.path, sig, err)
	}
}

// watchWatcher calls again whenever the watcher comes (back) on the bus.
func watchWatcher(conn *dbus.Conn, again func()) error {
	if err := conn.AddMatchSignal(
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, watcherName),
	); err != nil {
		return err
	}
	ch := make(chan *dbus.Signal, 8)
	conn.Signal(ch)
	go func() {
		for sig := range ch {
			if sig.Name != "org.freedesktop.DBus.NameOwnerChanged" || len(sig.Body) < 3 {
				continue
			}
			if owner, _ := sig.Body[2].(string); owner != "" {
				again()
			}
		}
	}()
	return nil
}
