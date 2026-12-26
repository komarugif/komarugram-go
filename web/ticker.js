// SPDX-License-Identifier: Unlicense OR MIT

// Ticks once a second for a hidden page (background.js).
setInterval(() => postMessage(0), 1000);
