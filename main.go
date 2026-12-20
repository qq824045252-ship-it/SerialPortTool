package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/app"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

func main() {
	opts, err := app.ParseCLI(os.Args[1:], os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		log.Fatal(err)
	}

	backend := serial.NewAppBackend(nil)
	var win *mygo.Window

	model := app.New(backend, func(fn func()) {
		if win != nil {
			win.Update(fn)
		} else {
			fn()
		}
	})

	if err := model.ApplyCLI(opts); err != nil {
		log.Fatal(err)
	}

	watchCtx, watchCancel := context.WithCancel(context.Background())

	mygo.App.WhenReady(func() {
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "Serial Assistant",
			Width:     1120,
			Height:    760,
			MinWidth:  880,
			MinHeight: 600,
			StateKey:  "serial_assistant_main",
			Content:   ui.View(model.View),
		})
		// Start polling only after the window exists: the watcher publishes
		// through win.Update, which must run on the UI thread.
		model.StartPortWatcher(watchCtx)

		model.ConfigFileDialog = func(export bool) (string, error) {
			filters := []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}}
			if export {
				return mygo.Dialog.Save(mygo.SaveDialogOptions{
					Parent: win, Title: "导出配置", DefaultPath: "serial-assistant.json", Filters: filters,
				})
			}
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: "导入配置", Filters: filters})
			if err != nil || len(paths) == 0 {
				return "", err
			}
			return paths[0], nil
		}

		model.RecordingFileDialog = func(save bool) (string, error) {
			filters := []mygo.FileFilter{{Name: "SQLite 录制", Extensions: []string{"db"}}}
			if save {
				return mygo.Dialog.Save(mygo.SaveDialogOptions{
					Parent: win, Title: "选择录制保存路径", DefaultPath: "capture.db", Filters: filters,
				})
			}
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: "选择回放录制", Filters: filters})
			if err != nil || len(paths) == 0 {
				return "", err
			}
			return paths[0], nil
		}

		model.RecordingExportDialog = func(kind string) (string, error) {
			switch kind {
			case "csv":
				return mygo.Dialog.Save(mygo.SaveDialogOptions{
					Parent: win, Title: "导出 CSV", DefaultPath: "capture.csv",
					Filters: []mygo.FileFilter{{Name: "CSV", Extensions: []string{"csv"}}},
				})
			case "parquet":
				return mygo.Dialog.Save(mygo.SaveDialogOptions{
					Parent: win, Title: "导出 Parquet", DefaultPath: "capture.parquet",
					Filters: []mygo.FileFilter{{Name: "Parquet", Extensions: []string{"parquet"}}},
				})
			}
			return mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent: win, Title: "导出原始字节", DefaultPath: "capture.bin",
				Filters: []mygo.FileFilter{{Name: "原始字节", Extensions: []string{"bin"}}},
			})
		}

		model.TerminalExportDialog = func(kind string) (string, error) {
			ext := "log"
			title := "导出终端日志"
			if kind == "hex" {
				ext, title = "txt", "导出终端 HEX 转储"
			}
			return mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent: win, Title: title, DefaultPath: "terminal." + ext,
				Filters: []mygo.FileFilter{{Name: "终端日志", Extensions: []string{ext, "txt", "log"}}},
			})
		}

		win.OnClosed(func() {
			watchCancel()
			if err := model.Shutdown(); err != nil {
				log.Printf("shutdown: %v", err)
			}
		})

		if opts.Connect {
			if err := model.Open(); err != nil {
				log.Printf("connect: %v", err)
			}
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
