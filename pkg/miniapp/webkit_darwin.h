// SPDX-License-Identifier: Unlicense OR MIT

#include <stdint.h>

enum {
    KGBack, KGForward, KGReload, KGShow, KGHide, KGPlace, KGClose,
    KGLoad, KGEval, KGWindowSize, KGWindowBounds
};

int kgHasProfiles(void);
void kgOpen(uintptr_t key, uintptr_t parent, const char *url, const char *profile,
            const char *script, int width, int height);
void kgCommand(uintptr_t key, int op, const char *text, uint64_t request,
               uint64_t frame, int x, int y, int width, int height);
