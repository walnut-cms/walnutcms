/**
 * The server's password length rule (`internal/security/passwords`). Length is
 * counted in Unicode code points, as the server counts it, so an emoji is one
 * character rather than two UTF-16 units.
 */
export const PASSWORD_MIN_LENGTH = 15;

export function passwordLength(password: string) {
  return Array.from(password).length;
}

export function meetsPasswordLength(password: string) {
  return passwordLength(password) >= PASSWORD_MIN_LENGTH;
}
