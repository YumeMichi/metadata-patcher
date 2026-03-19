package main

import (
	"flag"
	"fmt"
	"metadata-patcher/config"
	"metadata-patcher/patcher"
)

func main() {
	config.Init()
	flag.Parse()

	if err := patcher.XapkPatcher(); err != nil {
		fmt.Println(err)
	}
}
