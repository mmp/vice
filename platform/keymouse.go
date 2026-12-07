// platform/keymouse.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package platform

import (
	"strings"

	"github.com/AllenDang/cimgui-go/imgui"
)

type MouseState struct {
	Pos           [2]float32
	DeltaPos      [2]float32
	Down          [MouseButtonCount]bool
	Clicked       [MouseButtonCount]bool
	Released      [MouseButtonCount]bool
	DoubleClicked [MouseButtonCount]bool
	Dragging      [MouseButtonCount]bool
	DragDelta     [2]float32
	Wheel         [2]float32
}

const (
	MouseButtonPrimary imgui.MouseButton = iota
	MouseButtonSecondary
	MouseButtonTertiary
	MouseButtonCount
)

// NewMouseState returns the current state of the mouse as imgui reports it.
// deltaPos is the frame's mouse motion when the windowing backend is in
// mouse delta mode and the zero vector otherwise.
func NewMouseState(deltaPos [2]float32) *MouseState {
	io := imgui.CurrentIO()
	pos := imgui.MousePos()
	wx, wy := io.MouseWheelH(), io.MouseWheel()

	// With multi-viewport enabled, imgui.MousePos() returns OS screen
	// coordinates. Convert to main-window-relative coordinates.
	mainViewportPos := imgui.MainViewport().Pos()
	m := &MouseState{
		Pos:      [2]float32{pos.X - mainViewportPos.X, pos.Y - mainViewportPos.Y},
		DeltaPos: deltaPos,
		Wheel:    [2]float32{wx, wy},
	}

	for b := range MouseButtonCount {
		m.Down[b] = imgui.IsMouseDown(b)
		m.Released[b] = imgui.IsMouseReleased(b)
		m.Clicked[b] = imgui.IsMouseClickedBool(b)
		m.DoubleClicked[b] = imgui.IsMouseDoubleClicked(b)
		m.Dragging[b] = imgui.IsMouseDraggingV(b, 0)
		if m.Dragging[b] {
			delta := imgui.MouseDragDeltaV(b, 0.)
			m.DragDelta = [2]float32{delta.X, delta.Y}
			imgui.ResetMouseDragDeltaV(b)
		}
	}

	return m
}

type KeyboardState struct {
	Input string
	// A key shows up here once each time it is pressed (though repeatedly
	// if key repeat kicks in.)
	Pressed   map[imgui.Key]any
	HeldFKeys map[imgui.Key]any
}

// NewKeyboardState returns the keys that imgui reports as pressed this
// frame, along with the characters entered and the function keys that the
// windowing backend has seen held down.
func NewKeyboardState(input string, heldFKeys map[imgui.Key]any) *KeyboardState {
	keyboard := &KeyboardState{
		Input:     input,
		Pressed:   make(map[imgui.Key]any),
		HeldFKeys: heldFKeys,
	}

	// Map \ to END for laptops (hacky...)
	if strings.Contains(keyboard.Input, `\`) {
		keyboard.Input = strings.ReplaceAll(keyboard.Input, `\`, "")
		keyboard.Pressed[imgui.KeyEnd] = nil
	}

	if imgui.IsKeyPressedBool(imgui.KeyEnter) ||
		imgui.IsKeyPressedBool(imgui.KeyKeypadEnter) {
		keyboard.Pressed[imgui.KeyEnter] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyDownArrow) {
		keyboard.Pressed[imgui.KeyDownArrow] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyUpArrow) {
		keyboard.Pressed[imgui.KeyUpArrow] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyLeftArrow) {
		keyboard.Pressed[imgui.KeyLeftArrow] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyRightArrow) {
		keyboard.Pressed[imgui.KeyRightArrow] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyHome) {
		keyboard.Pressed[imgui.KeyHome] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyEnd) {
		keyboard.Pressed[imgui.KeyEnd] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyBackspace) {
		keyboard.Pressed[imgui.KeyBackspace] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyDelete) {
		keyboard.Pressed[imgui.KeyDelete] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyEscape) {
		keyboard.Pressed[imgui.KeyEscape] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyTab) {
		keyboard.Pressed[imgui.KeyTab] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyPageUp) {
		keyboard.Pressed[imgui.KeyPageUp] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyPageDown) {
		keyboard.Pressed[imgui.KeyPageDown] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyB) {
		keyboard.Pressed[imgui.KeyB] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyG) {
		keyboard.Pressed[imgui.KeyG] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyV) {
		keyboard.Pressed[imgui.KeyV] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyInsert) {
		keyboard.Pressed[imgui.KeyInsert] = nil
	}
	// For PTT
	if imgui.IsKeyPressedBool(imgui.KeySemicolon) {
		keyboard.Pressed[imgui.KeySemicolon] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyComma) {
		keyboard.Pressed[imgui.KeyComma] = nil
	}

	// Shift, Super, Control, Alt
	if imgui.IsKeyPressedBool(imgui.KeyLeftShift) {
		keyboard.Pressed[imgui.KeyLeftShift] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyLeftSuper) {
		keyboard.Pressed[imgui.KeyLeftSuper] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyLeftCtrl) {
		keyboard.Pressed[imgui.KeyLeftCtrl] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyLeftAlt) {
		keyboard.Pressed[imgui.KeyLeftAlt] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyRightShift) {
		keyboard.Pressed[imgui.KeyRightShift] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyRightSuper) {
		keyboard.Pressed[imgui.KeyRightSuper] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyRightCtrl) {
		keyboard.Pressed[imgui.KeyRightCtrl] = nil
	}
	if imgui.IsKeyPressedBool(imgui.KeyRightAlt) {
		keyboard.Pressed[imgui.KeyRightAlt] = nil
	}

	// F15-24
	for k := imgui.KeyF15; k <= imgui.KeyF24; k++ {
		if imgui.IsKeyPressedBool(k) {
			keyboard.Pressed[k] = nil
		}
	}

	for i := range 16 { // 16 f-keys on the STARS keyboard
		k := imgui.KeyF1 + imgui.Key(i)
		if imgui.IsKeyPressedBool(k) {
			keyboard.Pressed[k] = nil
		}
	}

	return keyboard
}

func (k *KeyboardState) KeyShift() bool {
	return imgui.CurrentIO().KeyShift()
}
func (k *KeyboardState) KeyControl() bool {
	return imgui.CurrentIO().KeyCtrl()
}
func (k *KeyboardState) KeyAlt() bool {
	return imgui.CurrentIO().KeyAlt()
}
func (k *KeyboardState) KeySuper() bool {
	return imgui.CurrentIO().KeySuper()
}

func (k *KeyboardState) WasPressed(key imgui.Key) bool {
	_, ok := k.Pressed[key]
	return ok
}

func (k *KeyboardState) IsFKeyHeld(key imgui.Key) bool {
	_, ok := k.HeldFKeys[key]
	return ok
}

var imguiKeyNames = map[imgui.Key]string{
	imgui.KeyTab:            "Tab",
	imgui.KeyLeftArrow:      "Left Arrow",
	imgui.KeyRightArrow:     "Right Arrow",
	imgui.KeyUpArrow:        "Up Arrow",
	imgui.KeyDownArrow:      "Down Arrow",
	imgui.KeyPageUp:         "Page Up",
	imgui.KeyPageDown:       "Page Down",
	imgui.KeyHome:           "Home",
	imgui.KeyEnd:            "End",
	imgui.KeyInsert:         "Insert",
	imgui.KeyDelete:         "Delete",
	imgui.KeyBackspace:      "Backspace",
	imgui.KeySpace:          "Space",
	imgui.KeyEnter:          "Enter",
	imgui.KeyEscape:         "Escape",
	imgui.KeyApostrophe:     "Apostrophe",
	imgui.KeyComma:          "Comma",
	imgui.KeyMinus:          "Minus",
	imgui.KeyPeriod:         "Period",
	imgui.KeySlash:          "Slash",
	imgui.KeySemicolon:      "Semicolon",
	imgui.KeyEqual:          "Equal",
	imgui.KeyLeftBracket:    "Left Bracket",
	imgui.KeyBackslash:      "Backslash",
	imgui.KeyOem102:         "OEM 102",
	imgui.KeyRightBracket:   "Right Bracket",
	imgui.KeyGraveAccent:    "Grave Accent",
	imgui.KeyCapsLock:       "Caps Lock",
	imgui.KeyScrollLock:     "Scroll Lock",
	imgui.KeyNumLock:        "Num Lock",
	imgui.KeyPrintScreen:    "Print Screen",
	imgui.KeyPause:          "Pause",
	imgui.KeyKeypad0:        "Keypad 0",
	imgui.KeyKeypad1:        "Keypad 1",
	imgui.KeyKeypad2:        "Keypad 2",
	imgui.KeyKeypad3:        "Keypad 3",
	imgui.KeyKeypad4:        "Keypad 4",
	imgui.KeyKeypad5:        "Keypad 5",
	imgui.KeyKeypad6:        "Keypad 6",
	imgui.KeyKeypad7:        "Keypad 7",
	imgui.KeyKeypad8:        "Keypad 8",
	imgui.KeyKeypad9:        "Keypad 9",
	imgui.KeyKeypadDecimal:  "Keypad Decimal",
	imgui.KeyKeypadDivide:   "Keypad Divide",
	imgui.KeyKeypadMultiply: "Keypad Multiply",
	imgui.KeyKeypadSubtract: "Keypad Subtract",
	imgui.KeyKeypadAdd:      "Keypad Add",
	imgui.KeyKeypadEnter:    "Keypad Enter",
	imgui.KeyKeypadEqual:    "Keypad Equal",
	imgui.KeyLeftShift:      "Left Shift",
	imgui.KeyLeftCtrl:       "Left Control",
	imgui.KeyLeftAlt:        "Left Alt",
	imgui.KeyLeftSuper:      "Left Super",
	imgui.KeyRightShift:     "Right Shift",
	imgui.KeyRightCtrl:      "Right Control",
	imgui.KeyRightAlt:       "Right Alt",
	imgui.KeyRightSuper:     "Right Super",
	imgui.KeyMenu:           "Menu",
	imgui.Key0:              "0",
	imgui.Key1:              "1",
	imgui.Key2:              "2",
	imgui.Key3:              "3",
	imgui.Key4:              "4",
	imgui.Key5:              "5",
	imgui.Key6:              "6",
	imgui.Key7:              "7",
	imgui.Key8:              "8",
	imgui.Key9:              "9",
	imgui.KeyA:              "A",
	imgui.KeyB:              "B",
	imgui.KeyC:              "C",
	imgui.KeyD:              "D",
	imgui.KeyE:              "E",
	imgui.KeyF:              "F",
	imgui.KeyG:              "G",
	imgui.KeyH:              "H",
	imgui.KeyI:              "I",
	imgui.KeyJ:              "J",
	imgui.KeyK:              "K",
	imgui.KeyL:              "L",
	imgui.KeyM:              "M",
	imgui.KeyN:              "N",
	imgui.KeyO:              "O",
	imgui.KeyP:              "P",
	imgui.KeyQ:              "Q",
	imgui.KeyR:              "R",
	imgui.KeyS:              "S",
	imgui.KeyT:              "T",
	imgui.KeyU:              "U",
	imgui.KeyV:              "V",
	imgui.KeyW:              "W",
	imgui.KeyX:              "X",
	imgui.KeyY:              "Y",
	imgui.KeyZ:              "Z",
	imgui.KeyF1:             "F1",
	imgui.KeyF2:             "F2",
	imgui.KeyF3:             "F3",
	imgui.KeyF4:             "F4",
	imgui.KeyF5:             "F5",
	imgui.KeyF6:             "F6",
	imgui.KeyF7:             "F7",
	imgui.KeyF8:             "F8",
	imgui.KeyF9:             "F9",
	imgui.KeyF10:            "F10",
	imgui.KeyF11:            "F11",
	imgui.KeyF12:            "F12",
	imgui.KeyF13:            "F13",
	imgui.KeyF14:            "F14",
	imgui.KeyF15:            "F15",
	imgui.KeyF16:            "F16",
	imgui.KeyF17:            "F17",
	imgui.KeyF18:            "F18",
	imgui.KeyF19:            "F19",
	imgui.KeyF20:            "F20",
	imgui.KeyF21:            "F21",
	imgui.KeyF22:            "F22",
	imgui.KeyF23:            "F23",
	imgui.KeyF24:            "F24",
	imgui.KeyNone:           "None",
	imgui.KeyMouseX1:        "Mouse Button 4",
	imgui.KeyMouseX2:        "Mouse Button 5",
}

func GetImGuiKeyName(key imgui.Key) string {
	if name, ok := imguiKeyNames[key]; ok {
		return name
	}
	return ""
}
