package gui

import (
	"fyne.io/fyne/v2"
	fyneapp "fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/lang"
	"fyne.io/fyne/v2/widget"

	"github.com/d-Martian/Kind-Miner/internal/config"
)

// RunConfigError shows a standalone window for an unreadable or invalid
// configuration and blocks until dismissed. It is used when the GUI cannot
// even begin startup because the existing config can't be loaded.
func RunConfigError(err error) {
	a := fyneapp.NewWithID(appID)
	a.Settings().SetTheme(kindTheme{})
	currentApp = a

	w := a.NewWindow(lang.L("kind-miner — configuration problem"))
	w.Resize(fyne.NewSize(480, 240))
	w.CenterOnScreen()

	title := canvas.NewText(lang.L("Configuration problem"), colorError)
	title.TextSize = textSize(20)
	title.TextStyle = fyne.TextStyle{Bold: true}

	msg := widget.NewLabel(err.Error())
	msg.Wrapping = fyne.TextWrapWord

	openCfg := widget.NewButton(lang.L("Open config"), func() { openInEditor(config.Path()) })
	quit := widget.NewButton(lang.L("Quit"), func() { a.Quit() })
	buttons := container.NewHBox(openCfg, widget.NewLabel(""), quit)

	w.SetContent(container.NewBorder(nil, buttons, nil, nil,
		container.NewPadded(container.NewVBox(title, msg))))
	w.ShowAndRun()
}
