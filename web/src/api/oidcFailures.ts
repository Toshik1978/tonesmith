// What to tell the user about a sign-in through a provider that failed. The server sends the browser back with the code
// of what went wrong in the error query parameter, when the sign-in starts and when it comes back from the provider
// (startOidc and oidcCallback in api/openapi.yaml). The codes are stable and the user never sees one; a test holds this
// table to those of the server. A code that the page does not know, such as internal_error, gets a general sentence.
//
// No sentence sends the reader to the password, which may be turned off: "another way" holds either way.
const messages: Record<string, string> = {
  flow_gone:
    'The sign-in expired or was started in another browser. Choose the provider again to start over.',
  session_required: 'Sign in first, then link the identity under Settings, Linked identities.',
  // A signed-in browser gets this code; the page of the linked identities answers it with a way to sign in again. Here
  // it is for a session that ended on the way.
  reconfirmation_required:
    'Linking needs a recent sign-in. Sign in again, then link the identity under Settings, Linked identities.',
  provider_denied: 'The provider did not let you in. Try again, or sign in another way.',
  provider_unavailable:
    'The provider could not be reached. Try again later, or sign in another way.',
  provider_not_found: 'This sign-in provider is not available. Choose another way to sign in.',
  not_verified: 'Your identity could not be verified by the provider. Try again.',
  sign_in_refused:
    'This identity is not linked to an account here. Sign in another way and link it under Settings, Linked identities, or ask an administrator for an invite.',
  identity_linked_elsewhere: 'This identity is already linked to another account.',
  provider_already_linked: 'An identity of this provider is already linked to your account.',
  link_gone: 'This invite has expired or has already been used. Ask for a new one.',
  email_taken: 'An account with this email already exists. Sign in instead.',
  throttled:
    'Too many sign-ins were started from your network. Try again in a few minutes, or sign in another way.',
  signed_in:
    'This browser is signed in, and joining would replace that session. Sign out first, then open the invite link again.',
  // A signed-in browser reads it on the page of the linked identities, any other on the sign-in page.
  cross_site_request:
    'For your safety, an identity is linked only from the page Linked identities, and an invite is joined only from its link.',
  // A link started in a tab of one user after another signed in in the same browser (expectedUser.ts). The browser has
  // a session, so it is read on the page of the linked identities, which is the other account's.
  other_user_signed_in:
    'Another account is signed in in this browser now, so nothing was linked, and this page is that account’s. To link an identity to your own account, sign out and sign in again.',
}

const general = 'Signing in with the provider failed. Try again.'

// Someone who was joining with an invite comes back to the sign-in page, whose links sign in and do not join, so what
// says to try again there would lead them astray: their invite is still open, and its link is where to go on. A code
// that is not here reads the same for them; link_gone and email_taken say that the invite is used up.
const joiningMessages: Record<string, string> = {
  flow_gone:
    'The sign-in expired or was started in another browser. Open your invite link again to join.',
  provider_denied:
    'The provider did not let you in. Open your invite link again to try again or to join another way.',
  provider_unavailable:
    'The provider could not be reached. Open your invite link again in a while to join.',
  provider_not_found:
    'This sign-in provider is not available. Open your invite link again to join another way.',
  not_verified:
    'Your identity could not be verified by the provider. Open your invite link again to try again.',
  identity_linked_elsewhere:
    'This identity is already linked to another account. Open your invite link again to join another way.',
  cross_site_request:
    'For your safety, joining starts only from the page of your invite. Open your invite link again.',
  throttled:
    'Too many sign-ins were started from your network. Open your invite link again in a few minutes.',
}

const joiningGeneral = 'Joining with the provider failed. Open your invite link again.'

export function oidcFailureMessage(code: string, { joining = false } = {}): string {
  if (joining && Object.hasOwn(joiningMessages, code)) {
    return joiningMessages[code]!
  }
  if (Object.hasOwn(messages, code)) {
    return messages[code]!
  }

  return joining ? joiningGeneral : general
}
