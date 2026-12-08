package service

// GPT-6.2 places top-level instructions after input, outside cacheable prefixes.
// Keep Chat system guidance in input as developer, including explicit cache
// breakpoints. The OAuth transform then only ensures the required instructions
// field exists; it must not copy this stable guidance into that field.
func preserveGPT62ChatSystemPrefix(body map[string]any) {
	input, ok := body["input"].([]any)
	if !ok {
		return
	}
	for _, item := range input {
		message, ok := item.(map[string]any)
		if ok && codexInputMessageRole(message) == "system" {
			message["role"] = "developer"
		}
	}
}
