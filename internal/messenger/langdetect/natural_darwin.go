// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && cgo

package langdetect

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework NaturalLanguage
#import <NaturalLanguage/NaturalLanguage.h>
#include <stdlib.h>
#include <string.h>

static char *identifyLanguage(const void *bytes, size_t length, double minimum) {
	@autoreleasepool {
		NSString *text = [[NSString alloc] initWithBytes:bytes length:length encoding:NSUTF8StringEncoding];
		if (!text.length) return NULL;
		// A recognizer accumulates evidence across calls. Start fresh for each message.
		NLLanguageRecognizer *recognizer = [NLLanguageRecognizer new];
		[recognizer processString:text];
		NSDictionary<NLLanguage, NSNumber *> *scores = [recognizer languageHypothesesWithMaximum:1];
		NLLanguage code = scores.allKeys.firstObject;
		if (!code || [code isEqualToString:NLLanguageUndetermined] || scores[code].doubleValue < minimum)
			return NULL;
		return strdup(code.UTF8String);
	}
}
*/
import "C"

import (
	"context"
	"unicode/utf8"
	"unsafe"
)

const maxText = 2000

type backend struct{}

func (*detector) identify(ctx context.Context, text string) (string, error) {
	minimum := MinProbability
	// Single words can narrowly favor a wrong language (e.g. "Привет"
	// as Bulgarian). Require a clearer result for short messages.
	if utf8.RuneCountInString(text) < 30 {
		minimum = 0.8
	}
	code := C.identifyLanguage(unsafe.Pointer(unsafe.StringData(text)), C.size_t(len(text)), C.double(minimum))
	defer C.free(unsafe.Pointer(code))
	return C.GoString(code), ctx.Err()
}
