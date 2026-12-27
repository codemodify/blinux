package screen

import (
	widgets "goframework.io/terminal-ui-widgets"
)

// choice is a row of a chooser: its title, and a word on its right.
type choice struct {
	title, detail string
}

// choose shows the framework's picker over the desk (widgets.OpenPicker,
// R1030): the rows filtered by their titles as one types; done is given
// the index of the row chosen, and not called when it is closed without a
// choice. While it is open the windows do not take the keyboard back.
func (thisRef *Screen) choose(title, placeholder string, rows []choice, done func(index int)) {
	pickerRows := make([]widgets.PickerRow, len(rows))
	for i, row := range rows {
		pickerRows[i] = widgets.PickerRow{Title: row.title, Detail: row.detail}
	}
	layer := widgets.OpenPicker(thisRef.app, title, placeholder, pickerRows, done)
	thisRef.overlay = layer
	layer.OnClose(func() {
		thisRef.app.Do(func() {
			if thisRef.overlay == layer {
				thisRef.overlay = nil
			}
			thisRef.sync()
		})
	})
}
