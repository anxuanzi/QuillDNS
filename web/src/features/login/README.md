# Sign in

The password sign-in page at `/login`, shown only when `QUILLDNS_PASSWORD` is set. It is mounted on its own (`LoginApp.vue`, chosen in `main.ts`) without the console shell, so it makes none of the console's data requests; the only call besides signing in is the public health check, for the version line. The colour mode is the one saved by the console.

The password is posted as JSON to `POST /auth/login`. On success the browser does a full load of the `?next=` page, which `safeNext` limits to a path on this site. A wrong password clears the field and keeps focus in it. Whenever an API call answers 401 (no session, or one lost to a restart), `lib/api.ts` sends the browser here with the current page as `next`.
