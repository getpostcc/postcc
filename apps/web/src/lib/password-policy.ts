export const PASSWORD_MIN_CHARACTERS = 8;
export const PASSWORD_MAX_CHARACTERS = 1024;

// OpenAPI string lengths and the Go handlers count Unicode code points. Array.from
// applies the same rule, unlike JavaScript's UTF-16 string length.
export function passwordCharacterCount(password: string) {
	return Array.from(password).length;
}

// Match the server: spaces and non-ASCII characters can contribute to length,
// but only ASCII letters, digits, and punctuation count towards the categories.
export function passwordHasRequiredTypes(password: string) {
	return (
		[/[A-Z]/, /[a-z]/, /[0-9]/, /[!-/:-@[-`{-~]/].filter((pattern) => pattern.test(password))
			.length >= 3
	);
}
