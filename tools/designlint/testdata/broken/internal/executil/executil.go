package executil

import "os/exec"

func Run(name string, args ...string) error { return exec.Command(name, args...).Run() }

func RedactURLQueries(s string) string { return s }

func Shell() error {
	return Run("echo", "-c") // not a shell
}

func BadShell(query string) error {
	return Run("sh", "-c", "yt-dlp "+query) // want subprocess
}
