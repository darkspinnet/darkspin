package game

// NativeNavigationMode identifies the installed actor's navigation birth
// contract. Unknown content must not be treated as a ground mover.
type NativeNavigationMode uint8

const (
	NativeNavigationUnknown NativeNavigationMode = iota
	NativeNavigationGround
	NativeNavigationNone
)
