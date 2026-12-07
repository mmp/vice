// eram/colors.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"github.com/mmp/vice/renderer"
)

// Color palette for ERAM rendering. Sub-structs group colors by where they
// are used: popup rows, menu chrome, floating views, scroll bars, the
// toolbar, badges, CRR, the point-out popup, and the pause-overlay. Same
// RGB values intentionally appear under several names when used in distinct
// places, so each call site can read with local context.
type (
	popupPalette struct {
		backgroundBlack, backgroundGrey, backgroundGreen, text renderer.RGB
	}
	menuPalette struct {
		titleBackground, titleText, titleLeftBorder, outerBorder renderer.RGB
		buttonOutline, buttonHoverOutline                        renderer.RGB
		rowDimOutline, rowHoverOutline                           renderer.RGB
		selectedItem                                             renderer.RGB
		currentValue                                             renderer.RGB
		scrollArrow, scrollDimArrow                              renderer.RGB
		tearoffOutline                                           renderer.RGB
	}
	viewPalette struct {
		text, clockText, opaqueBackground, border renderer.RGB
		buttonOutline, hoveredOutline             renderer.RGB
	}
	scrollPalette struct {
		background, border, arrow renderer.RGB
	}
	// toolbarPalette colors the toolbar buttons by their kind; see
	// toolbarButtonKind.
	toolbarPalette struct {
		background, submenuBackground renderer.RGB
		menuButton, menuOpen          renderer.RGB
		toggleButton, toggleOn        renderer.RGB
		incDecButton                  renderer.RGB
		commandButton, commandActive  renderer.RGB
		tearoffBar, tearoffBarTorn    renderer.RGB
		text, outline, hoveredOutline renderer.RGB
		deletionMark                  renderer.RGB
		prefSetCommand                renderer.RGB // SAVE and DELETE in the PREFSET menu
		dockGrid, dockTarget          renderer.RGB // a toolbar's slots while a button is dragged over it
		disabledText                  renderer.RGB
	}
	badgePalette struct {
		fill, torn, border renderer.RGB
	}
	crrPalette struct {
		panelButtonBackground, panelBorder, swatchHighlight renderer.RGB
		green, yellow, magenta, cyan, white, amber          renderer.RGB
	}
	pointOutPalette struct {
		cyan, white renderer.RGB
	}
	pauseOverlayPalette struct {
		background, text renderer.RGB
	}
	// saaPalette colors the special activity airspace by its status
	// (4.2.18.1).
	saaPalette struct {
		hot, cold renderer.RGB
	}
)

var colors = struct {
	// Main ERAM yellow used for datablocks, leader lines, J-rings, the
	// point-out indicator, and outline rectangles.
	yellow renderer.RGB

	// The non-ADS-B indicator's coral.
	coral renderer.RGB

	// Input-area status indicators.
	// TODO: Find the actual ERAM red and green values for these.
	errorRed, successGreen renderer.RGB

	// ERAM scope clear color.
	scopeBackground renderer.RGB

	// Default video map line color (used when a BCG slot has no group color).
	videoMapBase renderer.RGB

	// Data block VCI (Voice Channel Indicator) green.
	vciGreen renderer.RGB

	popup        popupPalette
	menu         menuPalette
	view         viewPalette
	scroll       scrollPalette
	toolbar      toolbarPalette
	badge        badgePalette
	crr          crrPalette
	pointOut     pointOutPalette
	pauseOverlay pauseOverlayPalette
	saa          saaPalette

	// The annotation colors, and the white of an annotation being created
	// or edited (3.1).
	annotation      [numAnnotationColors]renderer.RGB
	annotationFrame renderer.RGB
}{
	yellow:          renderer.RGB{R: .894, G: .894},
	coral:           renderer.RGBFromHex(0xFF99CC),
	errorRed:        renderer.RGB{R: 1, G: 0, B: 0},
	successGreen:    renderer.RGB{R: 0, G: 1, B: 0},
	scopeBackground: renderer.RGB{R: 0, G: 0, B: .506},
	videoMapBase:    renderer.RGB{R: .953, G: .953, B: .953},
	vciGreen:        renderer.RGB{R: 0.01, G: 1, B: 0.05},

	popup: popupPalette{
		backgroundBlack: renderer.RGB{R: 0, G: 0, B: 0},
		backgroundGrey:  renderer.RGB{R: 153.0 / 255.0, G: 153.0 / 255.0, B: 153.0 / 255.0},
		backgroundGreen: renderer.RGB{R: 0, G: 157.0 / 255.0, B: 0},
		text:            renderer.RGB{R: .85, G: .85, B: .85},
	},
	menu: menuPalette{
		titleBackground:    renderer.RGB{R: .78, G: .78, B: .78},
		titleText:          renderer.RGB{R: 1, G: 1, B: 1},
		titleLeftBorder:    renderer.RGB{R: 0, G: 0, B: 0},
		outerBorder:        renderer.RGB{R: 213.0 / 255.0, G: 213.0 / 255.0, B: 213.0 / 255.0},
		buttonOutline:      renderer.RGB{R: .38, G: .38, B: .38},
		buttonHoverOutline: renderer.RGB{R: .953, G: .953, B: .953},
		rowDimOutline:      renderer.RGB{R: .195, G: .195, B: .195},
		rowHoverOutline:    renderer.RGB{R: .624, G: .624, B: .624},
		selectedItem:       renderer.RGB{R: .3, G: .3, B: .6},
		currentValue:       renderer.RGB{R: .78, G: .46, B: .42}, // coral shading for the current value in datablock menus
		scrollArrow:        renderer.RGB{R: .7, G: .7, B: .7},
		scrollDimArrow:     renderer.RGB{R: .3, G: .3, B: .3},
		tearoffOutline:     renderer.RGB{R: 1, G: .761, B: 0},
	},
	view: viewPalette{
		text:             renderer.RGB{R: .85, G: .85, B: .85},
		clockText:        renderer.RGB{R: 1, G: 1, B: 1},
		opaqueBackground: renderer.RGB{R: 153.0 / 255.0, G: 153.0 / 255.0, B: 153.0 / 255.0},
		border:           renderer.RGB{R: .914, G: .914, B: .914},
		buttonOutline:    renderer.RGB{R: .38, G: .38, B: .38},
		hoveredOutline:   renderer.RGB{R: .953, G: .953, B: .953},
	},
	scroll: scrollPalette{
		background: renderer.RGB{R: 0, G: 0, B: 0},
		border:     renderer.RGB{R: 0.5, G: 0.5, B: 0.5},
		arrow:      renderer.RGB{R: 145.0 / 255.0, G: 145.0 / 255.0, B: 145.0 / 255.0},
	},
	toolbar: toolbarPalette{
		background:        renderer.RGB{R: .78, G: .78, B: .78},
		submenuBackground: renderer.RGB{R: .404, G: .404, B: .404},
		menuButton:        renderer.RGB{R: 0, G: 0, B: .867},
		menuOpen:          renderer.RGB{R: .556, G: .141, B: .141},
		toggleButton:      renderer.RGB{R: 0, G: 0, B: 0},
		toggleOn:          renderer.RGB{R: .78, G: .78, B: .78},
		incDecButton:      renderer.RGB{R: 0, G: .804, B: 0},
		commandButton:     renderer.RGB{R: 0, G: .804, B: .843},
		commandActive:     renderer.RGB{R: .867, G: .429, B: .267},
		tearoffBar:        renderer.RGB{R: 1, G: 1, B: .576},
		tearoffBarTorn:    renderer.RGB{R: .7, G: .7, B: .7},
		text:              renderer.RGB{R: .953, G: .953, B: .953},
		outline:           renderer.RGB{R: .38, G: .38, B: .38},
		hoveredOutline:    renderer.RGB{R: .953, G: .953, B: .953},
		deletionMark:      renderer.RGB{R: .953, G: .953, B: .953},
		prefSetCommand:    renderer.RGB{R: .173, G: .467, B: .475},
		dockGrid:          renderer.RGB{R: 0, G: .5, B: 0},
		dockTarget:        renderer.RGB{R: 0, G: 1, B: 0},
		disabledText:      renderer.RGB{R: .5, G: .5, B: .5},
	},
	badge: badgePalette{
		fill:   renderer.RGB{R: 159.0 / 255.0, G: 163.0 / 255.0, B: 9.0 / 255.0},
		torn:   renderer.RGB{R: 132.0 / 255.0, G: 132.0 / 255.0, B: 132.0 / 255.0},
		border: renderer.RGB{R: .5, G: .5, B: .5},
	},
	crr: crrPalette{
		panelButtonBackground: renderer.RGB{R: 0, G: 0, B: 0},
		panelBorder:           renderer.RGB{R: .6, G: .6, B: .6},
		swatchHighlight:       renderer.RGB{R: 1, G: 1, B: 1},
		green:                 renderer.RGB{R: .1, G: .9, B: .1},
		yellow:                renderer.RGBFromHex(0xB7B513),
		magenta:               renderer.RGBFromHex(0xB000B0),
		cyan:                  renderer.RGB{R: 0, G: .8, B: .8},
		white:                 renderer.RGB{R: .85, G: .85, B: .85},
		amber:                 renderer.RGB{R: .9, G: .7, B: .2},
	},
	pointOut: pointOutPalette{
		cyan:  renderer.RGB{R: 0, G: 1, B: 1},
		white: renderer.RGB{R: 1, G: 1, B: 1},
	},
	pauseOverlay: pauseOverlayPalette{
		background: renderer.RGB{R: 1, G: 0, B: 0},
		text:       renderer.RGB{R: 1, G: 1, B: 1},
	},
	saa: saaPalette{
		hot:  renderer.RGB{R: 1, G: .57, B: .3},
		cold: renderer.RGB{R: 1, G: 1, B: 1},
	},
	annotation: [numAnnotationColors]renderer.RGB{
		AnnotationGreen:  {R: .1, G: .9, B: .1},
		AnnotationCoral:  renderer.RGBFromHex(0xFF99CC),
		AnnotationWhite:  {R: .9, G: .9, B: .9},
		AnnotationYellow: {R: .894, G: .894},
	},
	annotationFrame: renderer.RGB{R: 1, G: 1, B: 1},
}
