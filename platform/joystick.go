// platform/joystick.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package platform

import "strconv"

type JoystickButton struct {
	JoystickGUID string
	Button       int
}

func GetJoystickButtonName(button JoystickButton) string {
	if button.JoystickGUID != "" && button.Button >= 0 {
		return "Button " + strconv.Itoa(button.Button+1)
	}
	return ""
}
