// What a page says about a new password before it is typed. The server holds the rule and refuses what breaks it;
// passwordRules.test.ts holds the number to the server's.
export const minPasswordLength = 12

export const passwordHint = `At least ${minPasswordLength} characters. Common passwords are refused.`
