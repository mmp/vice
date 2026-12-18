// platform/sdl2/microphone_darwin.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

//go:build darwin

package sdl2

/*
#cgo darwin CFLAGS: -x objective-c
#cgo darwin LDFLAGS: -framework AVFoundation

#import <AVFoundation/AVFoundation.h>

// Returns: 0=NotDetermined, 1=Restricted, 2=Denied, 3=Authorized
// (matches AVAuthorizationStatus enum values)
int getMicrophoneAuthorizationStatus() {
    AVAuthorizationStatus status = [AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
    return (int)status;
}

// Reports whether this executable's Info.plist explains its microphone use.
int mainBundleDeclaresMicrophoneUsage() {
    return [[NSBundle mainBundle] objectForInfoDictionaryKey:@"NSMicrophoneUsageDescription"] != nil;
}

// Request microphone access asynchronously. Shows the permission dialog
// but does not wait for the result. Check status again later.
void requestMicrophoneAccessAsync() {
    [AVCaptureDevice requestAccessForMediaType:AVMediaTypeAudio completionHandler:^(BOOL granted) {
        // Result is ignored - caller should check status again later
    }];
}
*/
import "C"

import "os"

// microphoneAuthorizationStatus returns the current microphone authorization status.
func microphoneAuthorizationStatus() micAuthStatus {
	return micAuthStatus(C.getMicrophoneAuthorizationStatus())
}

// canRequestMicrophoneAccess reports whether requestMicrophoneAccess can show
// the permission dialog. macOS asks on behalf of the "responsible" app: the
// app itself when launchd started it, but the terminal app when it was
// started from a shell. If the responsible app's Info.plist has no
// NSMicrophoneUsageDescription, macOS kills the process that asked. Vice
// cannot read a terminal's Info.plist, so it asks only when it is an app
// bundle that launchd started.
func canRequestMicrophoneAccess() bool {
	return os.Getppid() == 1 && C.mainBundleDeclaresMicrophoneUsage() != 0
}

// requestMicrophoneAccess triggers the microphone permission dialog.
// This is asynchronous - it returns immediately and the dialog is shown.
// Check microphoneAuthorizationStatus() again later to see the result.
func requestMicrophoneAccess() {
	C.requestMicrophoneAccessAsync()
}
