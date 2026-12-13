// Build-time adapter only: WTerm DOM + libghostty WASM for accurate
// VT/ncurses handling, including htop, alternate screens and cursor state.
import "@wterm/dom/css";
export { WTerm } from "@wterm/dom";
export { GhosttyCore } from "@wterm/ghostty";
