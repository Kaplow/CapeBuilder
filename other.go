//go:build !windows

package main

import (
	"fmt"
	"os"
	"sync/atomic"
)

var browserPid atomic.Uint32

func browsers() []string { return []string{os.Getenv("CAPE_BROWSER")} }
func openDefault(string) {}
func message(s string)   { fmt.Println("MESSAGE", s) }
func askSave(n string) int {
	fmt.Println("ASK", n)
	return map[string]int{"1": 1, "2": 2}[os.Getenv("CAPE_ANS")]
}
func pickFile(save bool, cur, name string) (string, error) {
	fmt.Println("PICK", save, cur, name)
	return os.Getenv("CAPE_PICK"), nil
}
func documents() string { return os.Getenv("CAPE_DOCS") }
func keepOpen()         { fmt.Println("KEEPOPEN") }
func closeWindow()      { fmt.Println("CLOSEWINDOW") }
func showWindow()       { fmt.Println("SHOWWINDOW") }
