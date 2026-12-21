// SPDX-License-Identifier: Unlicense OR MIT

package roundvideo

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AVFoundation -framework Foundation
#import <AVFoundation/AVFoundation.h>

// FFmpeg prompts on first capture. A bundle without usage descriptions
// would be killed by TCC instead of presenting the prompt.
static int canCapture(void) {
 @autoreleasepool {
 NSBundle *bundle = [NSBundle mainBundle];
 if ([[bundle.bundlePath pathExtension] isEqualToString:@"app"] &&
     (![bundle objectForInfoDictionaryKey:@"NSCameraUsageDescription"] ||
      ![bundle objectForInfoDictionaryKey:@"NSMicrophoneUsageDescription"])) return 0;
 for (AVMediaType type in @[AVMediaTypeVideo, AVMediaTypeAudio]) {
 AVAuthorizationStatus status = [AVCaptureDevice authorizationStatusForMediaType:type];
 if (status == AVAuthorizationStatusDenied || status == AVAuthorizationStatusRestricted) return 0;
 }
 return 1;
 }
}
*/
import "C"

func authorized() bool { return C.canCapture() != 0 }
