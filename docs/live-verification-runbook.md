# Live Verification Runbook

Use this checklist after deploying the setup-status fix to `myhomegot.com`.

## Preconditions

- Know whether the environment is a fresh install or an already initialized shop.
- Have a test username and password ready for non-production smoke checks.
- Use a browser session with no existing auth state, or open an incognito window.

## Critical path

1. Open `https://myhomegot.com/`.
2. Confirm the initial auth mode matches setup state:
   - Fresh environment: registration form is shown first.
   - Initialized environment: login form is shown first.
3. If this is a fresh environment, create the first account and confirm the UI reports account creation plus signed-in state.
4. If this is an initialized environment, sign in with the prepared test account and confirm the UI reports successful login.
5. Confirm the dashboard loads after authentication:
   - Welcome/dashboard header is visible.
   - Summary cards render without an error state.
   - The transactions panel is visible.
6. Create a transaction with a unique description such as `QA smoke YYYY-MM-DD HH:MM`:
   - Choose `income` or `expense`.
   - Enter a valid positive amount.
   - Provide category and occurred-at date/time.
   - Submit and confirm the success message appears.
7. Verify the dashboard reflects the new record:
   - Transaction count increases by 1.
   - The new description appears in recent transactions.
   - No auth/session-expired message appears during refresh.

## Failure signals to capture

- Home page shows the wrong auth mode for the current setup state.
- Registration succeeds but setup/login state does not flip.
- Login succeeds but dashboard does not load.
- Transaction submission returns an error or silently does nothing.
- Dashboard refreshes without the newly created transaction.

## Optional API spot checks

Use browser devtools or a REST client if the UI looks suspicious:

- `GET /api/setup/status` returns `200` with `initialized` and `user_count`.
- `POST /api/auth/register` returns `201` on first-user creation.
- `POST /api/auth/login` returns `200` with a token for valid credentials.
- `GET /api/dashboard` returns `200` after authentication.
- `POST /api/transactions` returns `201` and the created transaction payload.
