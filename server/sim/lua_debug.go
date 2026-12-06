package sim

import "errors"

func (e *luaCompiler) registerDebug() {
	debug := newLuaTable(nil)
	e.setNative(debug, "LogToConsole", luaLogToConsole)
	e.global.set(stringLuaKey("nDebug"), tableLuaValue(debug))
}

// Build-103 quest callbacks log after staging their gameplay intents. The
// deterministic compiler has no client console; this diagnostic has no gameplay
// effect and must not invalidate the already compiled objective/drop program.
func luaLogToConsole(arguments []luaValue) ([]luaValue, error) {
	if len(arguments) != 1 || arguments[0].kind != luaString {
		return nil, errors.New("console log arguments")
	}
	return nil, nil
}
