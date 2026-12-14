package main

import "embed"

//go:embed assets/mayor/*
var mayorAssets embed.FS

func readAsset(name string) ([]byte, error) { return mayorAssets.ReadFile("assets/mayor/" + name) }
