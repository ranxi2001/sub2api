export default {
  "twoFA": {
  "title": "2FA login and import",
  "label": "Initial login with email, password and 2FA",
  "hint": "2FA authorization requires a proxy. The current initial remote login integration cannot guarantee the selected egress, so requests are rejected before credentials are sent. Import existing OAuth credentials, configure a valid account proxy, and use the local Worker in Credential Operations.",
  "settings": "View relogin service settings",
  "credentials": "Login credentials",
  "placeholder": "email----password----2FA secret",
  "nameHint": "Leave the name empty to use the email; otherwise it is used as a prefix. Click Next to enter login credentials.",
  "invalid": "Enter 1–100 complete email, password and 2FA entries, one per line with no duplicate emails.",
  "start": "Log in and import",
  "retry": "Continue unfinished entries",
  "stop": "Stop this batch",
  "ownedJobs": "Some login tasks are unresolved, so this window must stay open. Continue unfinished entries to resume them, or stop this batch to clean them up. If cleanup fails, you can try again.",
  "reset": "Import another batch",
  "states": {
    "pending": "Pending",
    "login": "Logging in…",
    "importing": "Importing and enrolling in Credential Operations…",
    "created": "Imported and enrolled in Credential Operations",
    "skipped": "Existing account enrolled in Credential Operations",
    "failed": "Login incomplete; retry or check credentials and the initial login service",
    "importFailed": "Logged in; import or Credential Operations enrollment incomplete. Check encryption settings and retry"
  }
}
}
