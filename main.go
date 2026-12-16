package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/appinfo"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var icon []byte

func main() {
	app := NewApp()

	err := wails.Run(&options.App{
		Title:     appinfo.Name,
		Width:     1100,
		Height:    760,
		MinWidth:  720,
		MinHeight: 480,
		AssetServer: &assetserver.Options{
			Assets:  assets,
			Handler: app, // fotos de salas y personas
		},
		BackgroundColour:         &options.RGBA{R: 254, G: 247, B: 255, A: 255},
		EnableDefaultContextMenu: true, // copiar y pegar con el botón derecho
		OnStartup:                app.startup,
		OnShutdown:               app.shutdown,
		Bind:                     []any{app},
		// Soltar un fichero en la ventana no debe abrirlo en ella.
		DragAndDrop: &options.DragAndDrop{DisableWebViewDrop: true},
		// Una sola ventana: dos procesos no pueden compartir los datos cifrados.
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               "io.github.jimenezgarciaca.charla-desktop",
			OnSecondInstanceLaunch: app.onSecondInstance,
		},
		Linux: &linux.Options{
			Icon:        icon,
			ProgramName: "charla-desktop",
			// Valor que Wails aplica por defecto por problemas de algunas gráficas
			// (wailsapp/wails#2977). Se fija explícitamente.
			WebviewGpuPolicy: linux.WebviewGpuPolicyNever,
		},
		Windows: &windows.Options{
			Theme: windows.SystemDefault,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
