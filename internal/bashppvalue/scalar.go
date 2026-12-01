package bashppvalue

import "strconv"

// FitsScalar tests the mixed interpreter's numeric and boolean parameter formats.
// Other parameter types need session information and are left to the caller.
func FitsScalar(declared, value string) bool {
	switch declared {
	case "int":
		_, err := strconv.ParseInt(value, 10, strconv.IntSize)
		return err == nil
	case "int8":
		_, err := strconv.ParseInt(value, 10, 8)
		return err == nil
	case "int16":
		_, err := strconv.ParseInt(value, 10, 16)
		return err == nil
	case "int32", "rune":
		_, err := strconv.ParseInt(value, 10, 32)
		return err == nil
	case "int64":
		_, err := strconv.ParseInt(value, 10, 64)
		return err == nil
	case "uint", "uintptr":
		_, err := strconv.ParseUint(value, 10, strconv.IntSize)
		return err == nil
	case "uint8", "byte":
		_, err := strconv.ParseUint(value, 10, 8)
		return err == nil
	case "uint16":
		_, err := strconv.ParseUint(value, 10, 16)
		return err == nil
	case "uint32":
		_, err := strconv.ParseUint(value, 10, 32)
		return err == nil
	case "uint64":
		_, err := strconv.ParseUint(value, 10, 64)
		return err == nil
	case "float32":
		_, err := strconv.ParseFloat(value, 32)
		return err == nil
	case "float64":
		_, err := strconv.ParseFloat(value, 64)
		return err == nil
	case "complex64":
		_, err := strconv.ParseComplex(value, 64)
		return err == nil
	case "complex128":
		_, err := strconv.ParseComplex(value, 128)
		return err == nil
	case "bool":
		return value == "true" || value == "false"
	}
	return true
}
