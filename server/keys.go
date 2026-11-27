package main

import "strings"

// Codes de touches virtuelles Windows (VK_*), indexés par nom.
var vkNames = map[string]uint16{
	"backspace": 0x08, "tab": 0x09, "enter": 0x0D, "shift": 0xA0, "lshift": 0xA0, "rshift": 0xA1,
	"ctrl": 0xA2, "lctrl": 0xA2, "rctrl": 0xA3, "alt": 0xA4, "lalt": 0xA4, "ralt": 0xA5, "altgr": 0xA5,
	"pause": 0x13, "capslock": 0x14, "escape": 0x1B, "esc": 0x1B, "space": 0x20,
	"pageup": 0x21, "pagedown": 0x22, "end": 0x23, "home": 0x24,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28,
	"printscreen": 0x2C, "insert": 0x2D, "delete": 0x2E, "del": 0x2E,
	"win": 0x5B, "lwin": 0x5B, "rwin": 0x5C, "menu": 0x5D,
	"numlock": 0x90, "scrolllock": 0x91,
	"volumemute": 0xAD, "volumedown": 0xAE, "volumeup": 0xAF,
	"medianext": 0xB0, "mediaprev": 0xB1, "mediastop": 0xB2, "mediaplay": 0xB3,
	"num0": 0x60, "num1": 0x61, "num2": 0x62, "num3": 0x63, "num4": 0x64,
	"num5": 0x65, "num6": 0x66, "num7": 0x67, "num8": 0x68, "num9": 0x69,
}

// Touches qui exigent le drapeau "extended" en mode scancode.
var vkExtended = map[uint16]bool{
	0x21: true, 0x22: true, 0x23: true, 0x24: true, 0x25: true, 0x26: true, 0x27: true, 0x28: true,
	0x2D: true, 0x2E: true, 0x5B: true, 0x5C: true, 0x5D: true, 0xA3: true, 0xA5: true, 0x2C: true,
	0x90: true, 0xAD: true, 0xAE: true, 0xAF: true, 0xB0: true, 0xB1: true, 0xB2: true, 0xB3: true,
}

// Les touches multimédia n'ont pas de scancode fiable : on les envoie en VK.
var vkNoScan = map[uint16]bool{0xAD: true, 0xAE: true, 0xAF: true, 0xB0: true, 0xB1: true, 0xB2: true, 0xB3: true}

func init() {
	for c := 'a'; c <= 'z'; c++ {
		vkNames[string(c)] = uint16('A' + (c - 'a'))
	}
	for c := '0'; c <= '9'; c++ {
		vkNames[string(c)] = uint16(c)
	}
	for i := 1; i <= 12; i++ {
		vkNames["f"+itoa(i)] = uint16(0x70 + i - 1)
	}
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return string(rune('0'+i/10)) + string(rune('0'+i%10))
}

// lookupKey : "ctrl", "a", "F5", "mouse1"... -> (vk, souris?, bouton)
func lookupKey(name string) (vk uint16, isMouse bool, btn int, ok bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "mouse1", "lmb", "mouseleft":
		return 0, true, 0, true
	case "mouse2", "rmb", "mouseright":
		return 0, true, 1, true
	case "mouse3", "mmb", "mousemiddle":
		return 0, true, 2, true
	case "", "none":
		return 0, false, 0, false
	}
	v, ok := vkNames[n]
	return v, false, 0, ok
}

// Scancodes de position physique (disposition US). Utilisés pour la manette
// simulée : "w a s d" = touches Z Q S D sur un clavier AZERTY, comme les jeux l'attendent.
var physScan = map[string]uint16{
	"q": 0x10, "w": 0x11, "e": 0x12, "r": 0x13, "t": 0x14, "y": 0x15, "u": 0x16, "i": 0x17, "o": 0x18, "p": 0x19,
	"a": 0x1E, "s": 0x1F, "d": 0x20, "f": 0x21, "g": 0x22, "h": 0x23, "j": 0x24, "k": 0x25, "l": 0x26,
	"z": 0x2C, "x": 0x2D, "c": 0x2E, "v": 0x2F, "b": 0x30, "n": 0x31, "m": 0x32,
	"1": 0x02, "2": 0x03, "3": 0x04, "4": 0x05, "5": 0x06, "6": 0x07, "7": 0x08, "8": 0x09, "9": 0x0A, "0": 0x0B,
}
