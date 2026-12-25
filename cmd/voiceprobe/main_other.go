//go:build !linux

package main

import "fmt"

func main() { fmt.Println("voiceprobe runs on a Kindle.") }
