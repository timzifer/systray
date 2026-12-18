package systray

// MenuItem is one entry of the tray menu. Menus are values: to change one,
// build the new tree and pass it to Tray.SetMenu.
type MenuItem struct {
	Label    string
	Tooltip  string
	Icon     Icon
	Disabled bool
	// Checked shows a check mark next to the label.
	Checked bool
	// Submenu turns the item into a submenu; OnClick is ignored then.
	Submenu []MenuItem
	OnClick func()

	separator bool
}

// Separator returns a separator line.
func Separator() MenuItem { return MenuItem{separator: true} }

// IsSeparator reports whether the item is a separator line.
func (m MenuItem) IsSeparator() bool { return m.separator }

func cloneItems(items []MenuItem) []MenuItem {
	if items == nil {
		return nil
	}
	out := make([]MenuItem, len(items))
	for i, it := range items {
		it.Submenu = cloneItems(it.Submenu)
		out[i] = it
	}
	return out
}
