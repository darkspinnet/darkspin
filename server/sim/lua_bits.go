package sim

import (
	"math"
	"strconv"
	"strings"
)

func (e *luaCompiler) registerBitOperations(bit *luaTable) {
	e.setNative(bit, "Mask", func(arguments []luaValue) ([]luaValue, error) {
		if len(arguments) == 0 {
			return []luaValue{numberLuaValue(0)}, nil
		}
		mask := luaBitWord(arguments[0])
		for _, argument := range arguments[1:] {
			mask &^= luaBitWord(argument)
		}
		return []luaValue{numberLuaValue(float64(mask))}, nil
	})
	e.setNative(bit, "Not", func(arguments []luaValue) ([]luaValue, error) {
		const nativePositiveMask = int32(0x7fffffff)
		if len(arguments) == 0 {
			return []luaValue{numberLuaValue(float64(nativePositiveMask))}, nil
		}
		return []luaValue{numberLuaValue(float64(^luaBitWord(arguments[0]) & nativePositiveMask))}, nil
	})
	e.setNative(bit, "Xor", func(arguments []luaValue) ([]luaValue, error) {
		if len(arguments) != 2 {
			return []luaValue{numberLuaValue(0)}, nil
		}
		return []luaValue{numberLuaValue(float64(luaBitWord(arguments[0]) ^ luaBitWord(arguments[1])))}, nil
	})
	e.setNative(bit, "LShift", func(arguments []luaValue) ([]luaValue, error) {
		if len(arguments) != 2 {
			return []luaValue{numberLuaValue(0)}, nil
		}
		shift := uint(luaBitWord(arguments[1]) & 31)
		return []luaValue{numberLuaValue(float64(luaBitWord(arguments[0]) << shift))}, nil
	})
	e.setNative(bit, "RShift", func(arguments []luaValue) ([]luaValue, error) {
		if len(arguments) != 2 {
			return []luaValue{numberLuaValue(0)}, nil
		}
		shift := uint(luaBitWord(arguments[1]) & 31)
		return []luaValue{numberLuaValue(float64(luaBitWord(arguments[0]) >> shift))}, nil
	})
}

// Build 103 uses lua_tonumber and the low 32 bits of the truncated integer.
func luaBitWord(argument luaValue) int32 {
	number := float64(0)
	switch argument.kind {
	case luaNumber:
		number = argument.number
	case luaString:
		text := strings.TrimSpace(argument.text)
		parsed, err := strconv.ParseFloat(text, 64)
		if err != nil && strings.HasPrefix(strings.ToLower(text), "0x") {
			parsed, err = strconv.ParseFloat(text+"p0", 64)
		}
		if err != nil {
			return 0
		}
		number = parsed
	}
	if math.IsNaN(number) || number < -0x1p63 || number >= 0x1p63 {
		return 0
	}
	return int32(int64(number))
}
