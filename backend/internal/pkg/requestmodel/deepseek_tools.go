package requestmodel

// DeepSeekToolModel identifies only the five native HTTP tool routes. The
// provider does not require (and multipart OCR rejects) an injected model field.
func DeepSeekToolModel(path string) string {
	switch path {
	case "/v1/tools/search":
		return "deepseek-search"
	case "/v1/tools/fetch":
		return "deepseek-fetch"
	case "/v1/tools/tts":
		return "deepseek-tts"
	case "/v1/tools/asr":
		return "deepseek-asr"
	case "/v1/tools/ocr":
		return "deepseek-ocr"
	}
	return ""
}

// DeepSeekToolBodyLimit includes a bounded multipart envelope allowance.
func DeepSeekToolBodyLimit(path string) int64 {
	switch DeepSeekToolModel(path) {
	case "deepseek-asr":
		return (8 << 20) + (64 << 10)
	case "deepseek-ocr":
		return (100 << 20) + (64 << 10)
	case "deepseek-search", "deepseek-fetch", "deepseek-tts":
		return 64 << 10
	}
	return 0
}
