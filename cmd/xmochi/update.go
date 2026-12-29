package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/Lixiuxiu559/xMochi/internal/core"
	"github.com/Lixiuxiu559/xMochi/internal/update"
)

type updateOutput struct {
	Schema         int      `json:"schema"`
	Command        string   `json:"command"`
	Run            string   `json:"run"`
	Status         string   `json:"status"`
	Exit           int      `json:"exit"`
	Reasons        []string `json:"reasons"`
	CurrentVersion string   `json:"currentVersion"`
	LatestVersion  string   `json:"latestVersion,omitempty"`
	Result         string   `json:"result"`
	Message        string   `json:"message"`
	Asset          string   `json:"asset,omitempty"`
	InstalledPath  string   `json:"installedPath,omitempty"`
	Checksum       string   `json:"checksum,omitempty"`
	Warning        string   `json:"warning,omitempty"`
}

func runUpdate(jsonMode bool, runID string, args []string) int {
	if len(args) != 0 {
		return usageError(jsonMode, "update", runID, "update does not accept arguments")
	}
	outcome := update.RunUpdate(update.Options{
		CurrentVersion:  core.Version,
		APIURL:          update.APIURLFromEnv(),
		DownloadBaseURL: update.DownloadBaseURLFromEnv(),
		GOOS:            runtime.GOOS,
		GOARCH:          runtime.GOARCH,
	})
	status := "pass"
	exit := 0
	reasons := []string{}
	if outcome.Result == "failed" {
		status = "incomplete"
		exit = 2
		code := outcome.Reason
		if code == "" {
			code = "update_failed"
		}
		reasons = []string{code}
	}
	if jsonMode {
		outJSON(updateOutput{
			Schema: 1, Command: "update", Run: runID, Status: status, Exit: exit, Reasons: reasons,
			CurrentVersion: outcome.CurrentVersion, LatestVersion: outcome.LatestVersion,
			Result: outcome.Result, Message: outcome.Message, Asset: outcome.Asset,
			InstalledPath: outcome.InstalledPath, Checksum: outcome.Checksum, Warning: outcome.Warning,
		})
		return exit
	}
	if outcome.Result == "failed" {
		code := outcome.Reason
		if code == "" {
			code = "update_failed"
		}
		if outcome.Message != "" {
			fmt.Fprintf(os.Stderr, "update failed [%s]: %s\n", code, outcome.Message)
		} else {
			fmt.Fprintf(os.Stderr, "update failed [%s]\n", code)
		}
		return exit
	}
	if outcome.Result == "updated" {
		fmt.Printf("update: xmochi %s -> %s\n", outcome.CurrentVersion, outcome.LatestVersion)
		fmt.Printf("installed: %s\n", outcome.InstalledPath)
		fmt.Printf("asset: %s\nsha256: %s\n", outcome.Asset, outcome.Checksum)
		if outcome.Warning != "" {
			fmt.Fprintln(os.Stderr, "warning:", outcome.Warning)
		}
		return exit
	}
	fmt.Println(outcome.Message)
	return exit
}

func isTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if dn, err := os.Stat(os.DevNull); err == nil && os.SameFile(fi, dn) {
		return false
	}
	return true
}

func updateTerminalPresent() bool {
	return isTerminalFile(os.Stdout) || isTerminalFile(os.Stderr)
}

func maybeAutoUpdateNotify(args []string) {
	cacheBase, err := os.UserCacheDir()
	if err != nil {
		return
	}
	update.AutoCheck(update.AutoCheckConfig{
		CurrentVersion: core.Version,
		Args:           args,
		Interactive:    updateTerminalPresent(),
		Getenv:         os.Getenv,
		CacheDir:       filepath.Join(cacheBase, "xmochi"),
		APIURL:         update.APIURLFromEnv(),
		Now:            time.Now(),
		Stderr:         os.Stderr,
		Timeout:        update.AutoCheckTimeout,
	})
}
