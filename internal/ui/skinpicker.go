package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/rroy-ar/ytm-wmp/internal/skin"
	"github.com/rroy-ar/ytm-wmp/internal/ui/skinview"
)

const (
	maxSkinPathBytes   = 4096
	maxPickerErrBytes  = 2048
	skinPickerWinTitle = "Select Classic Winamp Skin"
)

var errNoSkinPickerTool = errors.New("no file picker tool found (install zenity or kdialog)")

// SkinPickerFunc opens an OS file dialog and returns the selected skin path
// (.wsz, .zip, or directory), or ("", nil) when the user cancels.
type SkinPickerFunc func(ctx context.Context, startDir string) (string, error)

func skinPickerCandidates(goos, desktopEnv, startDir string) [][]string {
	switch goos {
	case "darwin":
		if startDir != "" {
			return [][]string{{
				"osascript",
				"-e", "on run argv",
				"-e", `POSIX path of (choose file with prompt "Select Classic Winamp Skin (.wsz / .zip)" default location POSIX file (item 1 of argv))`,
				"-e", "end run",
				"--", startDir,
			}}
		}
		return [][]string{{
			"osascript",
			"-e", `POSIX path of (choose file with prompt "Select Classic Winamp Skin (.wsz / .zip)")`,
		}}
	case "windows":
		var initLine string
		if startDir != "" {
			escaped := strings.ReplaceAll(startDir, "'", "''")
			initLine = fmt.Sprintf("$d.InitialDirectory = '%s'; ", escaped)
		}
		script := "Add-Type -AssemblyName System.Windows.Forms; " +
			"$d = New-Object System.Windows.Forms.OpenFileDialog; " +
			"$d.Title = '" + skinPickerWinTitle + "'; " +
			"$d.Filter = 'Winamp Skins (*.wsz;*.zip)|*.wsz;*.zip|All files (*.*)|*.*'; " +
			initLine +
			"if ($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::Out.Write($d.FileName) }"
		return [][]string{
			{"powershell.exe", "-NoProfile", "-NonInteractive", "-Sta", "-Command", script},
			{"powershell", "-NoProfile", "-NonInteractive", "-Sta", "-Command", script},
		}
	default:
		dirArg := ""
		if startDir != "" {
			dirArg = filepath.Clean(startDir) + "/"
		}
		zenityArgs := []string{
			"--file-selection",
			"--title=" + skinPickerWinTitle,
			"--file-filter=Winamp skins (*.wsz *.zip) | *.wsz *.zip",
			"--file-filter=All files | *",
		}
		if dirArg != "" {
			zenityArgs = append(zenityArgs, "--filename="+dirArg)
		}

		yadArgs := []string{
			"--file",
			"--title=" + skinPickerWinTitle,
			"--file-filter=Winamp skins (*.wsz *.zip) | *.wsz *.zip",
			"--file-filter=All files | *",
		}
		if dirArg != "" {
			yadArgs = append(yadArgs, "--filename="+dirArg)
		}

		kdialogStart := "."
		if startDir != "" {
			kdialogStart = filepath.Clean(startDir)
		}

		zenityCmd := append([]string{"zenity"}, zenityArgs...)
		yadCmd := append([]string{"yad"}, yadArgs...)
		qarmaCmd := append([]string{"qarma"}, zenityArgs...)
		kdialogCmd := []string{"kdialog", "--title", skinPickerWinTitle, "--getopenfilename", kdialogStart, "*.wsz *.zip|Winamp skins (*.wsz *.zip)"}

		if strings.Contains(strings.ToUpper(desktopEnv), "KDE") {
			return [][]string{kdialogCmd, zenityCmd, yadCmd, qarmaCmd}
		}
		return [][]string{zenityCmd, yadCmd, qarmaCmd, kdialogCmd}
	}
}

func pickSkinFile(parent context.Context, startDir string) (string, error) {
	if parent == nil {
		parent = context.Background()
	}

	cands := skinPickerCandidates(runtime.GOOS, os.Getenv("XDG_CURRENT_DESKTOP"), startDir)
	var firstErr error
	for _, cand := range cands {
		bin, err := exec.LookPath(cand[0])
		if err != nil {
			continue
		}
		out, cancelled, err := runSkinPickerCommand(parent, bin, cand[1:])
		if parent.Err() != nil {
			return "", parent.Err()
		}
		if cancelled {
			return "", nil
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		return strings.TrimRight(out, "\r\n"), nil
	}
	if firstErr != nil {
		return "", firstErr
	}
	return "", errNoSkinPickerTool
}

type cappedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if rem := b.max - b.buf.Len(); rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func runSkinPickerCommand(ctx context.Context, bin string, args []string) (path string, cancelled bool, err error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	stdoutBuf := cappedBuffer{max: maxSkinPathBytes}
	stderrBuf := cappedBuffer{max: maxPickerErrBytes}
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	waitErr := cmd.Run()
	if waitErr == nil {
		return stdoutBuf.buf.String(), false, nil
	}

	stderrText := strings.TrimSpace(stderrBuf.buf.String())
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) && exitErr.ExitCode() == 1 {
		lower := strings.ToLower(stderrText)
		base := filepath.Base(bin)
		isCancel := !strings.Contains(lower, "cannot open display") && !strings.Contains(lower, "could not connect")
		if base == "osascript" {
			isCancel = strings.Contains(lower, "user canceled") || strings.Contains(lower, "-128")
		}
		if isCancel {
			return "", true, nil
		}
	}
	if stderrText != "" {
		return "", false, fmt.Errorf("skin picker (%s): %w: %s", filepath.Base(bin), waitErr, stderrText)
	}
	return "", false, fmt.Errorf("skin picker (%s): %w", filepath.Base(bin), waitErr)
}

func defaultSkinStartDir(skinPath string) string {
	if skinPath != "" {
		if info, err := os.Stat(skinPath); err == nil {
			dir := skinPath
			if !info.IsDir() {
				dir = filepath.Dir(skinPath)
			}
			if filepath.Base(filepath.Clean(dir)) != "dev-skin" {
				if abs, err := filepath.Abs(dir); err == nil {
					return abs
				}
				return dir
			}
		}
	}
	for _, candidate := range []string{filepath.Join("assets", "skins"), "skins"} {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			if abs, err := filepath.Abs(candidate); err == nil {
				return abs
			}
			return candidate
		}
	}
	return ""
}

func (g *Game) openSkinPicker() {
	if g.skinPickActive {
		return
	}
	picker := g.skinPicker
	if picker == nil {
		picker = pickSkinFile
	}
	startDir := defaultSkinStartDir(g.skinPath)
	g.skinPickActive = true
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		path, err := picker(g.ctx, startDir)
		if g.ctx.Err() != nil {
			return
		}
		if err != nil {
			g.sendSkinLoad(skinLoadResult{err: err})
			return
		}
		path = strings.TrimSpace(path)
		if path == "" {
			g.sendSkinLoad(skinLoadResult{})
			return
		}
		loaded, err := skin.Open(path)
		if g.ctx.Err() != nil {
			return
		}
		g.sendSkinLoad(skinLoadResult{path: path, skin: loaded, err: err})
	}()
}

func (g *Game) sendSkinLoad(res skinLoadResult) {
	if g.skinLoadCh == nil {
		return
	}
	select {
	case g.skinLoadCh <- res:
	case <-g.ctx.Done():
	}
}

func (g *Game) drainSkinLoads() {
	if g.skinLoadCh == nil {
		return
	}
	for {
		select {
		case res := <-g.skinLoadCh:
			g.skinPickActive = false
			if res.err != nil {
				g.setError(res.err.Error())
				continue
			}
			if res.skin == nil {
				continue
			}
			if g.view != nil {
				g.view.Deallocate()
			}
			g.skin = res.skin
			g.skinPath = res.path
			g.skinName = filepath.Base(res.path)
			g.view = skinview.New(res.skin)
			g.invalidatePanelCaches()
			g.clearError()
			g.markConfigDirty()
			g.setTransientStatus("SKIN: " + strings.ToUpper(g.skinName))
			g.pushToast(toastInfo, "Skin: "+g.skinName, defaultInfoToastTTL)
			slog.Info("skin reloaded", "path", res.path, "sheets", res.skin.SheetNames())
		default:
			return
		}
	}
}
