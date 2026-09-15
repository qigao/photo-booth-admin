const ORIGIN_PATTERN = /^https:\/\/[a-z0-9.-]+(?::[0-9]+)?$/i
export function validOrigin(value: string) { return ORIGIN_PATTERN.test(value) }
