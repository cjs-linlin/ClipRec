//go:build !windows

package main

import "os/exec"

func hideCommandWindow(cmd *exec.Cmd)           {}
func copyFileToClipboard(filename string) error { return nil }
func openNativeFolder(path string) error        { return nil }
func main()                                     {}
