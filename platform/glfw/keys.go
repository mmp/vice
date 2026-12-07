// platform/glfw/keys.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package glfw

import (
	"github.com/AllenDang/cimgui-go/imgui"
	glfw3 "github.com/go-gl/glfw/v3.4/glfw"
)

// Translation of ImGui_ImplGlfw_TranslateUntranslatedKey from imgui/backends/imgui_impl_glfw.cpp
func translateUntranslatedKey(key glfw3.Key, scancode int) glfw3.Key {
	if key >= glfw3.KeyKP0 && key <= glfw3.KeyKPEqual {
		return key
	}
	name := getKeyName(key, scancode)
	if len(name) == 1 {
		if name[0] >= '0' && name[0] <= '9' {
			return glfw3.Key0 + glfw3.Key(name[0]-'0')
		} else if name[0] >= 'A' && name[0] <= 'Z' {
			return glfw3.KeyA + glfw3.Key(name[0]-'A')
		} else if name[0] >= 'a' && name[0] <= 'z' {
			return glfw3.KeyA + glfw3.Key(name[0]-'a')
		} else {
			chars := map[byte]glfw3.Key{
				'`':  glfw3.KeyGraveAccent,
				'-':  glfw3.KeyMinus,
				'=':  glfw3.KeyEqual,
				'[':  glfw3.KeyLeftBracket,
				']':  glfw3.KeyRightBracket,
				'\\': glfw3.KeyBackslash,
				',':  glfw3.KeyComma,
				';':  glfw3.KeySemicolon,
				'\'': glfw3.KeyApostrophe,
				'.':  glfw3.KeyPeriod,
				'/':  glfw3.KeySlash,
			}
			if k, ok := chars[name[0]]; ok {
				return k
			}
		}
	}
	return key
}

// getKeyName returns GLFW's name for the key, or "" if it has none. Like
// imgui's GLFW backend, it ignores GLFW errors, which the glfw3 bindings
// turn into panics. Wayland reports scancodes above 255 (e.g., the Fn key)
// as invalid values.
func getKeyName(key glfw3.Key, scancode int) (name string) {
	defer func() {
		if recover() != nil {
			name = ""
		}
	}()
	return glfw3.GetKeyName(key, scancode)
}

func glfwKeyToImguiKey(keycode glfw3.Key) imgui.Key {
	switch keycode {
	case glfw3.KeyTab:
		return imgui.KeyTab
	case glfw3.KeyLeft:
		return imgui.KeyLeftArrow
	case glfw3.KeyRight:
		return imgui.KeyRightArrow
	case glfw3.KeyUp:
		return imgui.KeyUpArrow
	case glfw3.KeyDown:
		return imgui.KeyDownArrow
	case glfw3.KeyPageUp:
		return imgui.KeyPageUp
	case glfw3.KeyPageDown:
		return imgui.KeyPageDown
	case glfw3.KeyHome:
		return imgui.KeyHome
	case glfw3.KeyEnd:
		return imgui.KeyEnd
	case glfw3.KeyInsert:
		return imgui.KeyInsert
	case glfw3.KeyDelete:
		return imgui.KeyDelete
	case glfw3.KeyBackspace:
		return imgui.KeyBackspace
	case glfw3.KeySpace:
		return imgui.KeySpace
	case glfw3.KeyEnter:
		return imgui.KeyEnter
	case glfw3.KeyEscape:
		return imgui.KeyEscape
	case glfw3.KeyApostrophe:
		return imgui.KeyApostrophe
	case glfw3.KeyComma:
		return imgui.KeyComma
	case glfw3.KeyMinus:
		return imgui.KeyMinus
	case glfw3.KeyPeriod:
		return imgui.KeyPeriod
	case glfw3.KeySlash:
		return imgui.KeySlash
	case glfw3.KeySemicolon:
		return imgui.KeySemicolon
	case glfw3.KeyEqual:
		return imgui.KeyEqual
	case glfw3.KeyLeftBracket:
		return imgui.KeyLeftBracket
	case glfw3.KeyBackslash:
		return imgui.KeyBackslash
	case glfw3.KeyWorld1:
		return imgui.KeyOem102
	case glfw3.KeyWorld2:
		return imgui.KeyOem102
	case glfw3.KeyRightBracket:
		return imgui.KeyRightBracket
	case glfw3.KeyGraveAccent:
		return imgui.KeyGraveAccent
	case glfw3.KeyCapsLock:
		return imgui.KeyCapsLock
	case glfw3.KeyScrollLock:
		return imgui.KeyScrollLock
	case glfw3.KeyNumLock:
		return imgui.KeyNumLock
	case glfw3.KeyPrintScreen:
		return imgui.KeyPrintScreen
	case glfw3.KeyPause:
		return imgui.KeyPause
	case glfw3.KeyKP0:
		return imgui.KeyKeypad0
	case glfw3.KeyKP1:
		return imgui.KeyKeypad1
	case glfw3.KeyKP2:
		return imgui.KeyKeypad2
	case glfw3.KeyKP3:
		return imgui.KeyKeypad3
	case glfw3.KeyKP4:
		return imgui.KeyKeypad4
	case glfw3.KeyKP5:
		return imgui.KeyKeypad5
	case glfw3.KeyKP6:
		return imgui.KeyKeypad6
	case glfw3.KeyKP7:
		return imgui.KeyKeypad7
	case glfw3.KeyKP8:
		return imgui.KeyKeypad8
	case glfw3.KeyKP9:
		return imgui.KeyKeypad9
	case glfw3.KeyKPDecimal:
		return imgui.KeyKeypadDecimal
	case glfw3.KeyKPDivide:
		return imgui.KeyKeypadDivide
	case glfw3.KeyKPMultiply:
		return imgui.KeyKeypadMultiply
	case glfw3.KeyKPSubtract:
		return imgui.KeyKeypadSubtract
	case glfw3.KeyKPAdd:
		return imgui.KeyKeypadAdd
	case glfw3.KeyKPEnter:
		return imgui.KeyKeypadEnter
	case glfw3.KeyKPEqual:
		return imgui.KeyKeypadEqual
	case glfw3.KeyLeftShift:
		return imgui.KeyLeftShift
	case glfw3.KeyLeftControl:
		return imgui.KeyLeftCtrl
	case glfw3.KeyLeftAlt:
		return imgui.KeyLeftAlt
	case glfw3.KeyLeftSuper:
		return imgui.KeyLeftSuper
	case glfw3.KeyRightShift:
		return imgui.KeyRightShift
	case glfw3.KeyRightControl:
		return imgui.KeyRightCtrl
	case glfw3.KeyRightAlt:
		return imgui.KeyRightAlt
	case glfw3.KeyRightSuper:
		return imgui.KeyRightSuper
	case glfw3.KeyMenu:
		return imgui.KeyMenu
	case glfw3.Key0:
		return imgui.Key0
	case glfw3.Key1:
		return imgui.Key1
	case glfw3.Key2:
		return imgui.Key2
	case glfw3.Key3:
		return imgui.Key3
	case glfw3.Key4:
		return imgui.Key4
	case glfw3.Key5:
		return imgui.Key5
	case glfw3.Key6:
		return imgui.Key6
	case glfw3.Key7:
		return imgui.Key7
	case glfw3.Key8:
		return imgui.Key8
	case glfw3.Key9:
		return imgui.Key9
	case glfw3.KeyA:
		return imgui.KeyA
	case glfw3.KeyB:
		return imgui.KeyB
	case glfw3.KeyC:
		return imgui.KeyC
	case glfw3.KeyD:
		return imgui.KeyD
	case glfw3.KeyE:
		return imgui.KeyE
	case glfw3.KeyF:
		return imgui.KeyF
	case glfw3.KeyG:
		return imgui.KeyG
	case glfw3.KeyH:
		return imgui.KeyH
	case glfw3.KeyI:
		return imgui.KeyI
	case glfw3.KeyJ:
		return imgui.KeyJ
	case glfw3.KeyK:
		return imgui.KeyK
	case glfw3.KeyL:
		return imgui.KeyL
	case glfw3.KeyM:
		return imgui.KeyM
	case glfw3.KeyN:
		return imgui.KeyN
	case glfw3.KeyO:
		return imgui.KeyO
	case glfw3.KeyP:
		return imgui.KeyP
	case glfw3.KeyQ:
		return imgui.KeyQ
	case glfw3.KeyR:
		return imgui.KeyR
	case glfw3.KeyS:
		return imgui.KeyS
	case glfw3.KeyT:
		return imgui.KeyT
	case glfw3.KeyU:
		return imgui.KeyU
	case glfw3.KeyV:
		return imgui.KeyV
	case glfw3.KeyW:
		return imgui.KeyW
	case glfw3.KeyX:
		return imgui.KeyX
	case glfw3.KeyY:
		return imgui.KeyY
	case glfw3.KeyZ:
		return imgui.KeyZ
	case glfw3.KeyF1:
		return imgui.KeyF1
	case glfw3.KeyF2:
		return imgui.KeyF2
	case glfw3.KeyF3:
		return imgui.KeyF3
	case glfw3.KeyF4:
		return imgui.KeyF4
	case glfw3.KeyF5:
		return imgui.KeyF5
	case glfw3.KeyF6:
		return imgui.KeyF6
	case glfw3.KeyF7:
		return imgui.KeyF7
	case glfw3.KeyF8:
		return imgui.KeyF8
	case glfw3.KeyF9:
		return imgui.KeyF9
	case glfw3.KeyF10:
		return imgui.KeyF10
	case glfw3.KeyF11:
		return imgui.KeyF11
	case glfw3.KeyF12:
		return imgui.KeyF12
	case glfw3.KeyF13:
		return imgui.KeyF13
	case glfw3.KeyF14:
		return imgui.KeyF14
	case glfw3.KeyF15:
		return imgui.KeyF15
	case glfw3.KeyF16:
		return imgui.KeyF16
	case glfw3.KeyF17:
		return imgui.KeyF17
	case glfw3.KeyF18:
		return imgui.KeyF18
	case glfw3.KeyF19:
		return imgui.KeyF19
	case glfw3.KeyF20:
		return imgui.KeyF20
	case glfw3.KeyF21:
		return imgui.KeyF21
	case glfw3.KeyF22:
		return imgui.KeyF22
	case glfw3.KeyF23:
		return imgui.KeyF23
	case glfw3.KeyF24:
		return imgui.KeyF24
	default:
		return imgui.KeyNone
	}
}
