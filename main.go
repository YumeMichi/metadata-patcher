package main

import (
	"flag"
	"fmt"
	"metadata_patcher/config"
	"metadata_patcher/patcher"
)

func main() {
	config.Init()
	flag.Parse()

	if err := patcher.XapkPatcher(); err != nil {
		fmt.Println(err)
	}
}
