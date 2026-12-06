//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procVirtualAllocEx     = kernel32.NewProc("VirtualAllocEx")
	procVirtualFreeEx      = kernel32.NewProc("VirtualFreeEx")
	procCreateRemoteThread = kernel32.NewProc("CreateRemoteThread")
	procGetExitCodeThread  = kernel32.NewProc("GetExitCodeThread")
	procLoadLibraryW       = kernel32.NewProc("LoadLibraryW")
	procWaitForDebugEvent  = kernel32.NewProc("WaitForDebugEvent")
	procContinueDebugEvent = kernel32.NewProc("ContinueDebugEvent")
	procDebugProcessStop   = kernel32.NewProc("DebugActiveProcessStop")
)

const debugContinue = 0x00010002

type debugEventLoop struct {
	processID uint32
	ready     chan error
	done      chan struct{}
	stop      chan struct{}
}

func newDebugEventLoop(processID uint32) *debugEventLoop {
	return &debugEventLoop{
		processID: processID, ready: make(chan error, 1),
		done: make(chan struct{}), stop: make(chan struct{}),
	}
}

func (e *debugEventLoop) run() {
	defer close(e.done)
	isReady := false
	for {
		select {
		case <-e.stop:
			if !isReady {
				e.ready <- errors.New("debug event loop stopped before the first event")
			}
			return
		default:
		}
		var event [256]byte
		result, _, callErr := procWaitForDebugEvent.Call(
			uintptr(unsafe.Pointer(&event[0])), 100,
		)
		if result == 0 {
			if errors.Is(callErr, windows.ERROR_SEM_TIMEOUT) {
				continue
			}
			if !isReady {
				e.ready <- fmt.Errorf("eventWait: %w", callErr)
			}
			return
		}
		eventProcessID := *(*uint32)(unsafe.Pointer(&event[4]))
		eventThreadID := *(*uint32)(unsafe.Pointer(&event[8]))
		result, _, callErr = procContinueDebugEvent.Call(
			uintptr(eventProcessID), uintptr(eventThreadID), debugContinue,
		)
		if result == 0 {
			if !isReady {
				e.ready <- fmt.Errorf("eventContinue: %w", callErr)
			}
			return
		}
		if !isReady {
			isReady = true
			e.ready <- nil
		}
	}
}

func (e *debugEventLoop) detach() error {
	result, _, callErr := procDebugProcessStop.Call(uintptr(e.processID))
	close(e.stop)
	<-e.done
	if result == 0 {
		return fmt.Errorf("debugDetach: %w", callErr)
	}
	return nil
}

func launchInjected(
	ctx context.Context, gamePath, gameWorkingDirectory, fangPath string,
	gameArguments []string, serverAddress string, wineLaunch wineLaunchEnvironment,
) (err error) {
	observer := debugDetachedLaunchObserver()
	process, err := startInjectedProcess(ctx, gamePath, gameWorkingDirectory, fangPath, gameArguments, serverAddress, observer, wineLaunch.modManifest)
	if err != nil {
		return fmt.Errorf("launchStart: %w", err)
	}
	defer process.closeHandles()
	defer process.closeOnFailure(&err)
	cancellation := process.watch(ctx)
	defer cancellation.stop()
	err = process.resume(ctx, observer)
	if err != nil {
		return fmt.Errorf("launchResume: %w", err)
	}
	err = waitInjectedHandle(ctx, process.process, process.process)
	if err != nil {
		return fmt.Errorf("gameWait: %w", err)
	}
	err = ctx.Err()
	if err != nil {
		return fmt.Errorf("gameCancel: %w", err)
	}
	var exitCode uint32
	err = windows.GetExitCodeProcess(process.process, &exitCode)
	if err != nil {
		return fmt.Errorf("exitCode: %w", err)
	}
	if exitCode != 0 {
		reportErr := writeClientExitFailure(process.processID, exitCode)
		if reportErr != nil {
			return fmt.Errorf("exitReport: %w", errors.Join(gameExitError(exitCode), reportErr))
		}
		return gameExitError(exitCode)
	}
	return nil
}

// The observer is absent for ordinary launch. It never replaces the injector.
type injectedLaunchObserver interface {
	BeforeResume(ctx context.Context, process uintptr, moduleHandle uint32, fangPath string) error
	AfterResume(ctx context.Context, processID uint32) error
}

// Optional per-child overrides avoid mutating process-global launch state.
type injectedEnvironmentProvider interface {
	GameEnvironment() map[string]string
}

func startInjectedProcess(
	ctx context.Context, gamePath, gameWorkingDirectory, fangPath string,
	gameArguments []string, serverAddress string, observer injectedLaunchObserver, modManifests ...string,
) (ownedProcess *injectedProcess, err error) {
	err = ctx.Err()
	if err != nil {
		return nil, fmt.Errorf("launchContext: %w", err)
	}
	err = verifyFangForLaunch(fangPath)
	if err != nil {
		return nil, fmt.Errorf("fangPreflight: %w", err)
	}
	commandLine := windows.ComposeCommandLine(append([]string{gamePath}, gameArguments...))
	commandLinePointer, err := windows.UTF16PtrFromString(commandLine)
	if err != nil {
		return nil, fmt.Errorf("commandLine: %w", err)
	}
	workingDirectory, err := windows.UTF16PtrFromString(gameWorkingDirectory)
	if err != nil {
		return nil, fmt.Errorf("workingDir: %w", err)
	}
	startup := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{}))}
	process := windows.ProcessInformation{}
	var environmentEntries map[string]string
	environmentProvider, isEnvironmentProvided := observer.(injectedEnvironmentProvider)
	if isEnvironmentProvided {
		environmentEntries = environmentProvider.GameEnvironment()
	}
	isPrivateEnvironment := environmentEntries != nil
	environmentBlock := managedGameEnvironmentEntries(serverAddress, environmentEntries, modManifests...)
	creationFlags := uint32(windows.CREATE_DEFAULT_ERROR_MODE | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT)
	isWineDebugLaunch := os.Getenv("DARKSPIN_WINE_DEBUG_LAUNCH") == "1"
	if isWineDebugLaunch {
		creationFlags |= windows.DEBUG_ONLY_THIS_PROCESS
	}
	err = windows.CreateProcess(nil, commandLinePointer, nil, nil, false, creationFlags, &environmentBlock[0], workingDirectory, &startup, &process)
	if err != nil {
		return nil, fmt.Errorf("processCreate: %w", err)
	}
	ownedProcess = &injectedProcess{process: process.Process, thread: process.Thread, processID: process.ProcessId}
	defer ownedProcess.closeOnFailure(&err)
	cancellation := ownedProcess.watch(ctx)
	defer cancellation.stop()
	if !isPrivateEnvironment {
		err = writeClientProcessRegistration(process.ProcessId)
		if err != nil {
			return nil, fmt.Errorf("processRegister: %w", err)
		}
	}
	if isWineDebugLaunch {
		ownedProcess.stopDebug, err = continueDebugEvents(ctx, process.ProcessId)
		if err != nil {
			return nil, fmt.Errorf("debugStart: %w", err)
		}
	}
	if !isPrivateEnvironment {
		err = os.Unsetenv(launchJWTEnvironment)
		if err != nil {
			return nil, fmt.Errorf("jwtParentClear: %w", err)
		}
	}
	moduleHandle, err := injectDLL(ctx, process.Process, fangPath)
	if err != nil {
		return nil, fmt.Errorf("fangInject: %w", &fangLaunchError{cause: err})
	}
	err = callRemoteInitializer(ctx, process.Process, moduleHandle, fangPath)
	if err != nil {
		return nil, fmt.Errorf("fangInit: %w", &fangLaunchError{cause: err})
	}
	if ownedProcess.stopDebug != nil {
		err = ownedProcess.stopDebug()
		ownedProcess.stopDebug = nil
		if err != nil {
			return nil, fmt.Errorf("debugStop: %w", err)
		}
	}
	if observer != nil {
		err = observer.BeforeResume(ctx, uintptr(process.Process), moduleHandle, fangPath)
		if err != nil {
			return nil, fmt.Errorf("suspendedObserve: %w", err)
		}
	}
	err = ctx.Err()
	if err != nil {
		return nil, fmt.Errorf("startupContext: %w", err)
	}
	return ownedProcess, nil
}

func managedGameEnvironment(serverAddress string, modManifests ...string) []uint16 {
	return managedGameEnvironmentEntries(serverAddress, nil, modManifests...)
}

func managedGameEnvironmentEntries(serverAddress string, overrides map[string]string, modManifests ...string) []uint16 {
	managedPrefix := managedLaunchEnvironment + "="
	serverPrefix := serverAddressEnvironment + "="
	environmentEntries := make([]string, 0, len(os.Environ())+2)
	for _, entry := range os.Environ() {
		upperEntry := strings.ToUpper(entry)
		separator := strings.IndexByte(upperEntry, '=')
		if separator > 0 {
			isOverridden := false
			for name := range overrides {
				if strings.EqualFold(name, upperEntry[:separator]) {
					isOverridden = true
					break
				}
			}
			if isOverridden {
				continue
			}
		}
		if strings.HasPrefix(upperEntry, strings.ToUpper(managedPrefix)) ||
			strings.HasPrefix(upperEntry, strings.ToUpper(serverPrefix)) ||
			strings.HasPrefix(upperEntry, "DARKSPIN_MOD_MANIFEST=") {
			continue
		}
		environmentEntries = append(environmentEntries, entry)
	}
	environmentEntries = append(environmentEntries, managedPrefix+"1")
	if len(modManifests) == 1 && modManifests[0] != "" {
		environmentEntries = append(environmentEntries, "DARKSPIN_MOD_MANIFEST="+modManifests[0])
	}
	if serverAddress != "" {
		environmentEntries = append(environmentEntries, serverPrefix+serverAddress)
	}
	for name, contents := range overrides {
		environmentEntries = append(environmentEntries, name+"="+contents)
	}
	sort.Slice(environmentEntries, func(left, right int) bool {
		return strings.ToUpper(environmentEntries[left]) < strings.ToUpper(environmentEntries[right])
	})
	contents := strings.Join(environmentEntries, "\x00") + "\x00\x00"
	return utf16.Encode([]rune(contents))
}

func continueDebugEvents(ctx context.Context, processID uint32) (func() error, error) {
	eventLoop := newDebugEventLoop(processID)
	go eventLoop.run()
	var err error
	select {
	case err = <-eventLoop.ready:
	case <-ctx.Done():
		err = fmt.Errorf("debugContext: %w", ctx.Err())
	}
	if err != nil {
		close(eventLoop.stop)
		<-eventLoop.done
		return nil, fmt.Errorf("eventLoopReady: %w", err)
	}
	return eventLoop.detach, nil
}

func injectDLL(ctx context.Context, process windows.Handle, dllPath string) (uint32, error) {
	loaderAddress, err := gameLoaderAddress(ctx)
	if err != nil {
		return 0, fmt.Errorf("gameLoader: %w", err)
	}
	encodedPath, err := windows.UTF16FromString(dllPath)
	if err != nil {
		return 0, fmt.Errorf("dllPath: %w", err)
	}
	size := uintptr(len(encodedPath) * 2)
	remoteAddress, status, callErr := procVirtualAllocEx.Call(uintptr(process), 0, size, windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	if remoteAddress == 0 {
		return 0, fmt.Errorf("remoteAlloc[%d]: %w", status, callErr)
	}
	allocation := injectedRemoteAllocation{process: process, address: remoteAddress}
	defer allocation.release()
	var written uintptr
	err = windows.WriteProcessMemory(process, remoteAddress, (*byte)(unsafe.Pointer(&encodedPath[0])), size, &written)
	if err != nil {
		return 0, fmt.Errorf("remoteWrite: %w", err)
	}
	if written != size {
		return 0, errors.New("hook path was only partially written into game")
	}
	var threadID uint32
	thread, status, callErr := procCreateRemoteThread.Call(uintptr(process), 0, 0, loaderAddress, remoteAddress, 0, uintptr(unsafe.Pointer(&threadID)))
	if thread == 0 {
		return 0, fmt.Errorf("loaderStart[%d]: %w", status, callErr)
	}
	threadHandle := windows.Handle(thread)
	defer closeInjectedThread(threadHandle)
	allocation.isThreadRunning = true
	err = waitInjectedHandle(ctx, process, threadHandle)
	if err != nil {
		return 0, fmt.Errorf("loaderWait: %w", err)
	}
	allocation.isThreadRunning = false
	var moduleHandle uint32
	result, status, callErr := procGetExitCodeThread.Call(thread, uintptr(unsafe.Pointer(&moduleHandle)))
	if result == 0 {
		return 0, fmt.Errorf("loaderResult[%d]: %w", status, callErr)
	}
	if moduleHandle == 0 {
		return 0, errors.New("fang.dll failed to load in the game process")
	}
	return moduleHandle, nil
}

func callRemoteInitializer(ctx context.Context, process windows.Handle, moduleHandle uint32, dllPath string) error {
	functionRVA, err := exportedFunctionRVA(dllPath, "RecapInitializeThread")
	if err != nil {
		functionRVA, err = exportedFunctionRVA(dllPath, "RecapInitializeThread@4")
	}
	if err != nil {
		return fmt.Errorf("initializerRVA: %w", err)
	}
	initializerAddress := uintptr(moduleHandle) + uintptr(functionRVA)
	var threadID uint32
	thread, status, callErr := procCreateRemoteThread.Call(uintptr(process), 0, 0, initializerAddress, 0, 0, uintptr(unsafe.Pointer(&threadID)))
	if thread == 0 {
		return fmt.Errorf("initializerStart[%d]: %w", status, callErr)
	}
	threadHandle := windows.Handle(thread)
	defer closeInjectedThread(threadHandle)
	err = waitInjectedHandle(ctx, process, threadHandle)
	if err != nil {
		return fmt.Errorf("initializerWait: %w", err)
	}
	var exitCode uint32
	result, status, callErr := procGetExitCodeThread.Call(thread, uintptr(unsafe.Pointer(&exitCode)))
	if result == 0 {
		return fmt.Errorf("initializerResult[%d]: %w", status, callErr)
	}
	if exitCode != 0 {
		return fmt.Errorf("fang.dll hook initialization failed with code 0x%x", exitCode)
	}
	return nil
}
