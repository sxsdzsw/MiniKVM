package tray

// Options configures the lightweight native system tray / menu bar icon.
type Options struct {
	Title        string         // Short label (e.g. "MK" on macOS menu bar)
	Tooltip      string         // Hover tooltip / status text
	ShowSlots    bool           // Show Windows/Mac1/Mac2 quick-switch items (Master)
	OnSwitchSlot func(slot int) // Invoked on Master when user clicks a device slot
	OnSwapEdges  func()         // Invoked on Master to swap left/right Mac screen edges
	OnQuit       func()         // Invoked when user clicks Quit
}
