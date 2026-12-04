package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func init() {
	// Word automation runs only in a signed-in desktop session with Word
	// registered. The browser, services and other platforms use the estimate.
	var session uint32
	if windows.ProcessIdToSessionId(uint32(os.Getpid()), &session) != nil || session == 0 {
		return
	}
	key, err := registry.OpenKey(registry.CLASSES_ROOT, `Word.Application\CLSID`, registry.QUERY_VALUE)
	if err == nil {
		key.Close()
		desktopWordPaginator = paginateMicrosoftWord
	}
}

// The named job owns only the fresh automation instance, identified from its
// own document window. Closing our handle also cleans it up on cancellation.
func paginateMicrosoftWord(ctx context.Context, candidates [][]byte) ([]int, error) {
	dir, err := os.MkdirTemp("", "tracker-word-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	for i, doc := range candidates {
		if err = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.docx", i)), doc, 0600); err != nil {
			return nil, err
		}
	}
	name := `Local\` + filepath.Base(dir)
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	job, err := windows.CreateJobObject(nil, ptr)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(job)
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	timeout, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(timeout, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoLogo", "-NoProfile", "-NonInteractive", "-STA", "-Command", wordPageScript)
	cmd.Env = append(os.Environ(), "TRACKER_WORD_DIR="+dir, "TRACKER_WORD_JOB="+name)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.WaitDelay = 2 * time.Second
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var pages []int
	if err = json.Unmarshal(output, &pages); err != nil {
		return nil, err
	}
	for _, count := range pages {
		if count < 1 {
			return nil, errors.New("invalid Word page count")
		}
	}
	return pages, nil
}

const wordPageScript = `
$ErrorActionPreference = 'Stop'
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class WordWindow {
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint pid);
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode)] public static extern IntPtr OpenJobObject(uint access, bool inherit, string name);
    [DllImport("kernel32.dll")] public static extern bool AssignProcessToJobObject(IntPtr job, IntPtr process);
    [DllImport("kernel32.dll")] public static extern bool CloseHandle(IntPtr handle);
}
'@
$existing = @(Get-Process WINWORD -ErrorAction SilentlyContinue | ForEach-Object Id)
$word = New-Object -ComObject Word.Application
$owned = $false
$counts = @()
try {
    $scratch = $word.Documents.Add()
    try {
        [uint32]$wordPid = 0
        [void][WordWindow]::GetWindowThreadProcessId([IntPtr]$scratch.ActiveWindow.Hwnd, [ref]$wordPid)
        $process = Get-Process -Id $wordPid
        if ($existing -contains $wordPid -or $process.ProcessName -ne 'WINWORD' -or $word.Documents.Count -ne 1 -or $word.UserControl) {throw 'Word did not start a dedicated instance'}
        $owned = $true
        $job = [WordWindow]::OpenJobObject(1, $false, $env:TRACKER_WORD_JOB)
        try {
            if ($job -eq [IntPtr]::Zero -or ![WordWindow]::AssignProcessToJobObject($job,$process.Handle)) {throw 'Could not isolate Word'}
        } finally {if ($job -ne [IntPtr]::Zero) {[void][WordWindow]::CloseHandle($job)}}
    } finally {$scratch.Close([ref]0); [void][Runtime.InteropServices.Marshal]::FinalReleaseComObject($scratch)}
    $word.Visible = $false
    $word.DisplayAlerts = 0
    $word.AutomationSecurity = 3
    foreach ($file in (Get-ChildItem -LiteralPath $env:TRACKER_WORD_DIR -Filter '*.docx' -File | Sort-Object Name)) {
        $doc = $word.Documents.Open($file.FullName,$false,$true,$false)
        try {
            $doc.Repaginate()
            $count = $doc.ComputeStatistics(2)
            $counts += $count
        } finally {$doc.Close([ref]0); [void][Runtime.InteropServices.Marshal]::FinalReleaseComObject($doc)}
        if ($count -eq 1) {break}
    }
} finally {
    if ($owned) {$word.Quit([ref]0)}
    [void][Runtime.InteropServices.Marshal]::FinalReleaseComObject($word)
}
ConvertTo-Json -Compress -InputObject $counts
`
