//go:build !linux

package main

func lockMemoryJob(path string) (func(), error) { return func() {}, nil }
