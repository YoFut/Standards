package service

import "os/exec"

func List() {
	_ = exec.Command("ls", "-l")
}
