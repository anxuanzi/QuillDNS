# Lookup

Asks this QuillDNS instance a question exactly as a client would (`POST /api/v1/dns/resolve`) and explains the answer: which source answered (local record, cache or upstream), the response code, the records returned and how long it took. The question is in the URL (`/lookup?name=db.internal&type=A`), so opening the link runs the lookup. Recent lookups are remembered in the browser only.
