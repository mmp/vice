// gui/files_native.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

//go:build !js

package gui

import "github.com/ncruces/zenity"

// selectDirectory opens the system's directory dialog with the given title
// and returns the directory chosen, or "" if the user canceled the dialog.
func selectDirectory(title string) (string, error) {
	p, err := zenity.SelectFile(zenity.Title(title), zenity.Directory())
	if err == zenity.ErrCanceled {
		return "", nil
	}
	return p, err
}
