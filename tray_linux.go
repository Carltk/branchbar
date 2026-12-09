//go:build linux

package main

// The top-panel chip: one StatusNotifierItem, the tray protocol GNOME's
// AppIndicator extension, KDE and most Wayland bars draw in their top panel
// (the same shape as SessionLights' items). A left click calls Activate. A
// right click shows the item's menu, which only exists over dbusmenu: GNOME's
// host never calls ContextMenu.

import (
	"log"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const (
	sniIface     = "org.kde.StatusNotifierItem"
	menuIface    = "com.canonical.dbusmenu"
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

// newTrayItem exports the item at path, with its menu at menuPath.
func newTrayItem(conn *dbus.Conn, path, menuPath dbus.ObjectPath, id string, onActivate func()) (*trayItem, error) {
	t := &trayItem{conn: conn, path: path}
	if err := conn.Export(sniMethods{onActivate: onActivate}, path, sniIface); err != nil {
		return nil, err
	}
	str := func(v string) *prop.Prop { return &prop.Prop{Value: v, Emit: prop.EmitFalse} }
	props, err := prop.Export(conn, path, prop.Map{sniIface: {
		"Category":                str("ApplicationStatus"),
		"Id":                      str(id),
		"Title":                   str("BranchBar"),
		"Status":                  str("Active"),
		"WindowId":                {Value: int32(0), Emit: prop.EmitFalse},
		"IconName":                str(""),
		"IconPixmap":              {Value: []pixmap{}, Emit: prop.EmitFalse},
		"ItemIsMenu":              {Value: false, Emit: prop.EmitFalse},
		"Menu":                    {Value: menuPath, Emit: prop.EmitFalse},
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

// ---- dbusmenu ----------------------------------------------------------------

// menuEntry is one line of the right-click menu.
type menuEntry struct {
	Label string
	Run   func()
}

// menuLayout is dbusmenu's (ia{sv}av): id, properties, children.
type menuLayout struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

// menuProps is one entry of GetGroupProperties' a(ia{sv}).
type menuProps struct {
	ID    int32
	Props map[string]dbus.Variant
}

// menuEvent is one entry of EventGroup's a(isvu).
type menuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

// trayMenu is a flat menu: id 0 is the root, entries are 1..n.
type trayMenu struct{ entries []menuEntry }

func (m *trayMenu) props(id int32) map[string]dbus.Variant {
	if id == 0 {
		return map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}
	}
	return map[string]dbus.Variant{
		"label":   dbus.MakeVariant(m.entries[id-1].Label),
		"enabled": dbus.MakeVariant(true),
		"visible": dbus.MakeVariant(true),
	}
}

func (m *trayMenu) valid(id int32) bool { return id >= 0 && int(id) <= len(m.entries) }

func (m *trayMenu) GetLayout(parent, depth int32, names []string) (uint32, menuLayout, *dbus.Error) {
	if !m.valid(parent) {
		return 0, menuLayout{}, dbus.MakeFailedError(errNoItem)
	}
	l := menuLayout{ID: parent, Props: m.props(parent), Children: []dbus.Variant{}}
	if parent == 0 && depth != 0 {
		for i := range m.entries {
			id := int32(i + 1)
			l.Children = append(l.Children, dbus.MakeVariant(menuLayout{ID: id, Props: m.props(id), Children: []dbus.Variant{}}))
		}
	}
	return 1, l, nil
}

func (m *trayMenu) GetGroupProperties(ids []int32, names []string) ([]menuProps, *dbus.Error) {
	var out []menuProps
	if len(ids) == 0 {
		for i := 0; i <= len(m.entries); i++ {
			ids = append(ids, int32(i))
		}
	}
	for _, id := range ids {
		if m.valid(id) {
			out = append(out, menuProps{ID: id, Props: m.props(id)})
		}
	}
	return out, nil
}

func (m *trayMenu) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	if !m.valid(id) {
		return dbus.Variant{}, dbus.MakeFailedError(errNoItem)
	}
	if v, ok := m.props(id)[name]; ok {
		return v, nil
	}
	return dbus.Variant{}, dbus.MakeFailedError(errNoItem)
}

func (m *trayMenu) Event(id int32, eventID string, data dbus.Variant, ts uint32) *dbus.Error {
	if eventID == "clicked" && id > 0 && m.valid(id) {
		go m.entries[id-1].Run()
	}
	return nil
}

func (m *trayMenu) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	for _, e := range events {
		m.Event(e.ID, e.EventID, e.Data, e.Timestamp)
	}
	return []int32{}, nil
}

func (m *trayMenu) AboutToShow(id int32) (bool, *dbus.Error) { return false, nil }

func (m *trayMenu) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}

type menuErr string

func (e menuErr) Error() string { return string(e) }

const errNoItem = menuErr("no such menu item")

const menuIntrospect = `<interface name="com.canonical.dbusmenu">
<property name="Version" type="u" access="read"/>
<property name="TextDirection" type="s" access="read"/>
<property name="Status" type="s" access="read"/>
<property name="IconThemePath" type="as" access="read"/>
<method name="GetLayout"><arg type="i" name="parentId" direction="in"/><arg type="i" name="recursionDepth" direction="in"/><arg type="as" name="propertyNames" direction="in"/><arg type="u" name="revision" direction="out"/><arg type="(ia{sv}av)" name="layout" direction="out"/></method>
<method name="GetGroupProperties"><arg type="ai" name="ids" direction="in"/><arg type="as" name="propertyNames" direction="in"/><arg type="a(ia{sv})" name="properties" direction="out"/></method>
<method name="GetProperty"><arg type="i" name="id" direction="in"/><arg type="s" name="name" direction="in"/><arg type="v" name="value" direction="out"/></method>
<method name="Event"><arg type="i" name="id" direction="in"/><arg type="s" name="eventId" direction="in"/><arg type="v" name="data" direction="in"/><arg type="u" name="timestamp" direction="in"/></method>
<method name="EventGroup"><arg type="a(isvu)" name="events" direction="in"/><arg type="ai" name="idErrors" direction="out"/></method>
<method name="AboutToShow"><arg type="i" name="id" direction="in"/><arg type="b" name="needUpdate" direction="out"/></method>
<method name="AboutToShowGroup"><arg type="ai" name="ids" direction="in"/><arg type="ai" name="updatesNeeded" direction="out"/><arg type="ai" name="idErrors" direction="out"/></method>
<signal name="ItemsPropertiesUpdated"><arg type="a(ia{sv})" name="updatedProps"/><arg type="a(ias)" name="removedProps"/></signal>
<signal name="LayoutUpdated"><arg type="u" name="revision"/><arg type="i" name="parent"/></signal>
<signal name="ItemActivationRequested"><arg type="i" name="id"/><arg type="u" name="timestamp"/></signal>
</interface>`

// exportMenu publishes m at path.
func exportMenu(conn *dbus.Conn, path dbus.ObjectPath, m *trayMenu) error {
	if err := conn.Export(m, path, menuIface); err != nil {
		return err
	}
	if _, err := prop.Export(conn, path, prop.Map{menuIface: {
		"Version":       {Value: uint32(3), Emit: prop.EmitFalse},
		"TextDirection": {Value: "ltr", Emit: prop.EmitFalse},
		"Status":        {Value: "normal", Emit: prop.EmitFalse},
		"IconThemePath": {Value: []string{}, Emit: prop.EmitFalse},
	}}); err != nil {
		return err
	}
	return exportIntrospect(conn, path, menuIntrospect)
}
