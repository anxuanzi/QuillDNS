"""Browser acceptance and screenshot tests against the actual embedded Vue SPA.

Run against a disposable database: the test creates, edits and deletes DNS
records and changes the upstream resolvers.
"""
import json
import os
import re
import shutil
import socket
import struct
import time
from pathlib import Path
from urllib.request import Request, urlopen

from playwright.sync_api import expect, sync_playwright

BASE = os.getenv("QUILLDNS_E2E_BASE", "http://127.0.0.1:18080")
DNS_PORT = int(os.getenv("QUILLDNS_E2E_DNS_PORT", "11053"))
SHOTS = Path("tests/e2e/screenshots")


def api(method, path, body=None):
    request = Request(
        BASE + path,
        data=json.dumps(body).encode() if body is not None else None,
        method=method,
        headers={"Content-Type": "application/json"},
    )
    with urlopen(request, timeout=15) as response:
        content = response.read()
        return json.loads(content) if content else None


def records():
    return api("GET", "/api/v1/records")["data"]


def record(name):
    return next((item for item in records() if item["name"] == name), None)


def screenshot(page, filename):
    page.screenshot(path=str(SHOTS / filename), full_page=True, animations="disabled")


def send_dns_query(hostname, expect_answer=True):
    """Create actual UDP DNS traffic; the management lookup API does not log queries."""
    question = b"".join(bytes([len(label)]) + label.encode("ascii") for label in hostname.split(".")) + bytes([0])
    packet = struct.pack("!HHHHHH", 0xBEEF, 0x0100, 1, 0, 0, 0) + question + struct.pack("!HH", 1, 1)
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as connection:
        connection.settimeout(5)
        connection.sendto(packet, ("127.0.0.1", DNS_PORT))
        response, _ = connection.recvfrom(4096)
        assert len(response) >= 12 and struct.unpack("!H", response[0:2])[0] == 0xBEEF
        if expect_answer:
            assert struct.unpack("!H", response[6:8])[0] >= 1, "DNS override did not return an answer"


def assert_chart_geometry(page, minimum):
    """Every chart must render inside its own card and never spill over a neighbour."""
    charts = page.locator("figure.chart")
    assert charts.count() >= minimum, f"Expected at least {minimum} charts, found {charts.count()}"
    for chart in charts.all():
        card = chart.locator("xpath=ancestor::section[contains(@class, 'qd-card')][1]").bounding_box()
        image = chart.locator(".plot svg").bounding_box()
        assert card and image, "Chart SVG failed to render"
        assert image["width"] > 120 and image["height"] > 80, "Chart collapsed"
        assert image["x"] >= card["x"] - 1 and image["x"] + image["width"] <= card["x"] + card["width"] + 1, "Chart escapes its card horizontally"
        assert image["y"] >= card["y"] - 1 and image["y"] + image["height"] <= card["y"] + card["height"] + 1, "Chart escapes its card vertically"


def assert_no_overflow(page, where):
    assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth + 1"), f"Horizontal overflow on {where}"


def assert_pointer(element):
    assert element.evaluate("(el) => getComputedStyle(el).cursor") == "pointer", "Interactive control needs cursor: pointer"


def assert_menu_shows_every_option(page, trigger, expected):
    """A select keeps its width whatever is chosen and never cuts an option short."""
    trigger.click()
    options = page.get_by_role("option")
    expect(options.filter(has_text=expected).first).to_be_visible()
    clipped = options.evaluate_all(
        "(nodes) => nodes.filter((node) => [...node.querySelectorAll('*')].some((part) => part.scrollWidth > part.clientWidth + 1)).map((node) => node.innerText)")
    assert not clipped, f"Menu options are truncated: {clipped}"
    # The list sits inside the menu's padding, hence the allowance.
    menu = page.get_by_role("listbox").bounding_box()
    assert menu["width"] >= trigger.bounding_box()["width"] - 12, "Menu is narrower than its control"
    page.keyboard.press("Escape")
    expect(page.get_by_role("listbox")).to_be_hidden()


def query_of(page):
    return dict(pair.split("=", 1) for pair in page.url.split("?", 1)[1].split("&")) if "?" in page.url else {}


def seed():
    for name, kind, value in [
        ("api.internal.test", "A", "10.0.0.20"),
        ("verify.internal.test", "TXT", "quilldns=verified"),
        ("db.prod.internal.test", "A", "10.0.0.31"),
        ("cache.prod.internal.test", "A", "10.0.0.31"),
        ("db.staging.internal.test", "A", "10.0.0.41"),
    ]:
        api("POST", "/api/v1/records", {"name": name, "type": kind, "value": value, "ttl": 300})
    for _ in range(12):
        send_dns_query("api.internal.test")
    send_dns_query("db.prod.internal.test")
    for _ in range(40):
        overview = api("GET", "/api/v1/metrics/overview?window=1h")
        if overview["current"]["queries"] >= 13:
            break
        time.sleep(0.25)
    assert overview["current"]["queries"] >= 13, "Query statistics were not persisted"
    assert overview["current"]["local"] >= 13, "Local answers were not attributed to local records"


def launch(runner):
    # CI uses the already installed runner Chrome. Elsewhere, point
    # QUILLDNS_E2E_CHROMIUM at a browser binary or let Playwright use its own.
    custom = os.getenv("QUILLDNS_E2E_CHROMIUM")
    if custom:
        return runner.chromium.launch(executable_path=custom, headless=True)
    if shutil.which("google-chrome"):
        return runner.chromium.launch(channel="chrome", headless=True)
    return runner.chromium.launch(headless=True)


# Set while a test injects a server failure on purpose, so the browser's own
# "failed to load resource" report for it is not counted as a glitch.
EXPECTED_FAILURE = {"active": False}


def watch(page, problems):
    """Fail on anything a user would experience as a glitch."""
    def unexpected(text):
        if not EXPECTED_FAILURE["active"]:
            problems.append(text)

    page.on("pageerror", lambda error: problems.append("uncaught: " + str(error)))
    page.on("console", lambda message: unexpected("console: " + message.text) if message.type == "error" else None)
    page.on("response", lambda response: unexpected(f"HTTP {response.status} {response.request.method} {response.url}")
            if response.status >= 500 else None)
    # The console must be fully self-contained: no fonts, icons or scripts from the internet.
    page.on("request", lambda request: problems.append("external request: " + request.url)
            if not request.url.startswith((BASE, "data:", "blob:")) else None)


def test_overview(page):
    response = page.goto(BASE, wait_until="networkidle")
    assert response and response.status == 200
    expect(page.get_by_role("heading", name="Overview", exact=True)).to_be_visible()
    for label in ("Queries", "Response time · p95", "Cache hit rate", "Failure rate"):
        expect(page.locator(".stat .qd-label", has_text=label)).to_be_visible()
    for title in ("Query traffic", "Answer sources", "Response time", "Errors", "Top queried names", "Top clients", "Upstream resolvers"):
        expect(page.get_by_role("heading", name=title, exact=True)).to_be_visible()
    # The seeded traffic is visible as real numbers, not placeholders.
    expect(page.locator(".bars .label", has_text="api.internal.test")).to_be_visible(timeout=15000)
    assert_chart_geometry(page, 3)

    # Light by default; the dark preference persists across reloads.
    assert page.locator("html").evaluate("(node) => node.classList.contains('light')")
    page.get_by_role("button", name="Switch to dark theme").click()
    assert page.locator("html").evaluate("(node) => node.classList.contains('dark')")
    screenshot(page, "00-dark-overview.png")
    page.reload(wait_until="networkidle")
    assert page.locator("html").evaluate("(node) => node.classList.contains('dark')")
    toggle = page.get_by_role("button", name="Switch to light theme")
    assert_pointer(toggle)
    toggle.click()
    assert page.locator("html").evaluate("(node) => node.classList.contains('light')")

    # The crosshair reads every series at the hovered moment.
    plot = page.locator("figure.chart .plot svg").first
    box = plot.bounding_box()
    page.mouse.move(box["x"] + box["width"] * 0.98, box["y"] + box["height"] * 0.5)
    tip = page.locator("figure.chart .tip").first
    expect(tip).to_be_visible()
    for series in ("Local records", "Cache", "Upstream", "Total"):
        expect(tip.get_by_text(series, exact=True)).to_be_visible()
    page.mouse.move(0, 0)
    screenshot(page, "01-overview.png")

    # The time range lives in the URL, survives a reload and follows the reader to the log.
    ranges = page.get_by_role("group", name="Time range")
    ranges.get_by_role("button", name="1h").click()
    page.wait_for_url(re.compile(r"\?range=1h$"))
    page.reload(wait_until="networkidle")
    expect(page.get_by_role("group", name="Time range").get_by_role("button", name="1h")).to_have_attribute("aria-pressed", "true")
    page.get_by_role("link", name="Query Logs").click()
    page.wait_for_url(re.compile(r"/queries\?range=1h$"))
    expect(page.get_by_role("heading", name="Query Logs", exact=True)).to_be_visible()

    # Dashboard rows drill into the log with the matching filter applied.
    page.go_back()
    page.locator(".bars a.row", has_text="api.internal.test").first.click()
    page.wait_for_url(re.compile(r"/queries\?.*name=api\.internal\.test"))
    expect(page.locator("table.qlog tbody tr").first).to_be_visible()


def test_records(page):
    page.goto(BASE + "/records", wait_until="networkidle")
    expect(page.get_by_role("heading", name="DNS Records", exact=True)).to_be_visible()
    table = page.locator("table.rtable")
    # Related names are grouped: one zone, with prod as a sub-group of two names.
    expect(table.locator("tr.group.top", has_text="internal.test")).to_be_visible()
    prod = table.locator("tr.group:not(.top)", has_text="prod")
    expect(prod).to_be_visible()
    expect(table.locator("tr.record", has_text="db.prod")).to_be_visible()
    # A branch with a single name is folded into its row instead of becoming a group.
    expect(table.locator("tr.group", has_text="staging")).to_have_count(0)
    expect(table.locator("tr.record", has_text="db.staging")).to_be_visible()
    # Usage from the query log shows which records are in use.
    expect(table.locator("tr.record", has_text="api").locator("td.hits")).to_have_text(re.compile(r"1[2-9]"), timeout=15000)
    screenshot(page, "02-records.png")

    # Collapsing a group hides its rows; the choice is remembered.
    prod.locator(".group-toggle").click()
    expect(table.locator("tr.record", has_text="db.prod")).to_have_count(0)
    page.reload(wait_until="networkidle")
    expect(page.locator("table.rtable tr.record", has_text="db.prod")).to_have_count(0)
    page.get_by_role("button", name="Collapse all groups").click()
    expect(page.locator("table.rtable tr.record")).to_have_count(0)
    page.get_by_role("button", name="Expand all groups").click()
    expect(page.locator("table.rtable tr.record", has_text="db.prod")).to_be_visible()

    # Filters and grouping are part of the URL, so a view can be shared.
    type_filter = page.get_by_label("Filter by record type")
    wide = type_filter.bounding_box()["width"]
    assert_menu_shows_every_option(page, type_filter, "TXT")
    type_filter.click()
    page.get_by_role("option", name=re.compile("^A")).first.click()
    page.keyboard.press("Escape")
    page.wait_for_url(re.compile(r"type=A"))
    assert abs(type_filter.bounding_box()["width"] - wide) < 1, "The type filter changes width with its value"
    assert_menu_shows_every_option(page, type_filter, "TXT")
    page.get_by_role("button", name="Clear filters").click()
    assert_menu_shows_every_option(page, page.get_by_label("Filter by status"), "Disabled")

    page.get_by_label("Filter records").fill("10.0.0.31")
    page.wait_for_url(re.compile(r"q=10\.0\.0\.31"))
    expect(page.locator("table.rtable tr.record")).to_have_count(2)
    page.get_by_role("group", name="Group records by").get_by_role("button", name="Targets").click()
    page.wait_for_url(re.compile(r"group=target"))
    page.reload(wait_until="networkidle")
    expect(page.get_by_label("Filter records")).to_have_value("10.0.0.31")
    expect(page.locator("table.rtable tr.group.top", has_text="10.0.0.31")).to_be_visible()
    expect(page.locator("table.rtable tr.record")).to_have_count(2)
    screenshot(page, "03-records-by-target.png")
    page.get_by_role("button", name="Clear filters").click()
    page.get_by_role("group", name="Group records by").get_by_role("button", name="Flat").click()
    page.get_by_role("button", name="Queries", exact=True).click()
    page.wait_for_url(re.compile(r"sort=queries"))
    expect(page.locator("table.rtable tr.record").first).to_contain_text("api.internal.test")
    page.get_by_role("group", name="Group records by").get_by_role("button", name="Zones").click()

    # Create through the editor.
    add = page.get_by_role("button", name="Add record")
    assert_pointer(add)
    add.click()
    page.wait_for_url(re.compile(r"new=1"))
    dialog = page.get_by_role("dialog", name="Add DNS record")
    expect(dialog).to_be_visible()
    screenshot(page, "04-add-record.png")
    create = dialog.get_by_role("button", name="Create record")
    # Client-side validation explains what is wrong before anything is sent.
    create.click()
    expect(dialog.get_by_text("Enter the hostname this record answers for")).to_be_visible()
    dialog.get_by_label("Name", exact=True).fill("browser.internal.test")
    dialog.get_by_label("IPv4 address").fill("10.10.20.300")
    expect(dialog.get_by_text("Not an IPv4 address")).to_be_visible()
    dialog.get_by_label("IPv4 address").fill("10.10.20.30")
    dialog.get_by_label("Note").fill("created by the browser test")
    expect(dialog.locator(".preview code")).to_contain_text("browser.internal.test.")
    create.click()
    expect(dialog).to_be_hidden(timeout=15000)
    expect(page.locator("table.rtable tr.record", has_text="browser")).to_be_visible()
    created = record("browser.internal.test.")
    assert created and created["value"] == "10.10.20.30" and created["note"] == "created by the browser test"
    assert "new=" not in page.url, "Closing the editor must clear its URL parameter"

    # A rejected save keeps the editor open, shows the server's reason and stays usable.
    def fail_create(route):
        if route.request.method == "POST":
            route.fulfill(status=500, content_type="application/json", body='{"error":"simulated storage failure"}')
        else:
            route.continue_()
    EXPECTED_FAILURE["active"] = True
    page.route("**/api/v1/records", fail_create)
    page.get_by_role("button", name="Add record").click()
    dialog = page.get_by_role("dialog", name="Add DNS record")
    dialog.get_by_label("Name", exact=True).fill("recovery.internal.test")
    dialog.get_by_label("IPv4 address").fill("10.0.0.55")
    create = dialog.get_by_role("button", name="Create record")
    create.click()
    expect(dialog.get_by_role("alert").get_by_text("simulated storage failure")).to_be_visible(timeout=15000)
    expect(create).to_be_enabled()
    assert create.locator(".animate-spin").count() == 0, "Create spinner remained active after failure"
    page.unroute("**/api/v1/records", fail_create)
    create.click()
    expect(dialog).to_be_hidden(timeout=15000)
    EXPECTED_FAILURE["active"] = False
    assert record("recovery.internal.test.")

    # A record is addressable: its edit form opens straight from a link.
    page.goto(BASE + "/records?edit=" + created["id"], wait_until="networkidle")
    dialog = page.get_by_role("dialog", name="Edit record")
    expect(dialog.get_by_label("Name", exact=True)).to_have_value("browser.internal.test")
    dialog.get_by_role("button", name="1 hour").click()
    dialog.get_by_role("button", name="Save changes").click()
    expect(dialog).to_be_hidden(timeout=15000)
    assert record("browser.internal.test.")["ttl"] == 3600

    # The inline switch disables a record without opening it.
    row = page.locator("table.rtable tr.record", has_text="recovery")
    row.get_by_role("switch").click()
    expect(row.get_by_text("Disabled")).to_be_visible(timeout=15000)
    assert record("recovery.internal.test.")["enabled"] is False

    # Bulk edit: select the prod group and retarget both records in one atomic change.
    page.locator("table.rtable tr.group", has_text="prod").get_by_role("checkbox").check()
    bulk = page.get_by_role("toolbar", name="Bulk actions")
    expect(bulk).to_contain_text("2 selected")
    screenshot(page, "05-bulk-select.png")
    bulk.get_by_role("button", name="Retarget").click()
    dialog = page.get_by_role("dialog", name="Retarget 2 records")
    dialog.get_by_label("New value").fill("10.0.0.99")
    dialog.get_by_role("button", name="Apply").click()
    expect(dialog).to_be_hidden(timeout=15000)
    assert record("db.prod.internal.test.")["value"] == "10.0.0.99"
    assert record("cache.prod.internal.test.")["value"] == "10.0.0.99"
    bulk.get_by_role("button", name="Clear selection").click()
    expect(bulk).to_be_hidden()

    # Import: paste a hosts line and a zone line, review, apply.
    page.get_by_role("button", name="Import").click()
    dialog = page.get_by_role("dialog", name="Import records")
    dialog.get_by_label("Records to import").fill(
        "10.0.7.1  wifi.office.test printer.office.test\n"
        "api.internal.test. 300 IN A 10.0.0.20\n"
        "broken.office.test A not-an-ip\n"
    )
    expect(dialog.get_by_text("2 to create")).to_be_visible()
    expect(dialog.get_by_text("1 skipped")).to_be_visible()
    expect(dialog.get_by_text("1 invalid")).to_be_visible()
    screenshot(page, "06-import.png")
    dialog.get_by_role("button", name="Import 2 records").click()
    expect(dialog).to_be_hidden(timeout=15000)
    assert record("wifi.office.test.") and record("printer.office.test.")
    assert not record("broken.office.test.")
    expect(page.locator("table.rtable tr.group.top", has_text="office.test")).to_be_visible()

    # Delete asks first, and says what will happen.
    row = page.locator("table.rtable tr.record", has_text="printer")
    row.get_by_role("button", name="Actions for printer.office.test").click()
    page.get_by_role("menuitem", name="Delete").click()
    confirm = page.get_by_role("dialog", name="Delete this record?")
    expect(confirm).to_contain_text("printer.office.test")
    confirm.get_by_role("button", name="Delete record").click()
    expect(page.locator("table.rtable tr.record", has_text="printer")).to_have_count(0, timeout=15000)
    assert not record("printer.office.test.")


def test_lookup(page):
    # The question is in the URL, so opening the link runs the lookup.
    page.goto(BASE + "/lookup?name=browser.internal.test", wait_until="networkidle")
    expect(page.get_by_text("Answered by a local record")).to_be_visible(timeout=15000)
    expect(page.locator(".answers")).to_contain_text("10.10.20.30")
    screenshot(page, "07-lookup.png")
    page.get_by_label("Name to look up").fill("missing.internal.invalid")
    page.get_by_role("button", name="Resolve").click()
    page.wait_for_url(re.compile(r"name=missing\.internal\.invalid"))
    expect(page.locator(".verdict")).to_be_visible(timeout=20000)
    expect(page.get_by_role("link", name="Answer this name locally")).to_be_visible()
    expect(page.locator(".history button")).to_have_count(2)

    picker = page.get_by_label("Record type")
    narrow = picker.bounding_box()["width"]
    assert_menu_shows_every_option(page, picker, "CNAME")
    picker.click()
    page.get_by_role("option", name="CNAME").click()
    assert abs(picker.bounding_box()["width"] - narrow) < 1, "The type select changes width with its value"


def test_queries(page):
    page.goto(BASE + "/queries?name=api.internal.test.&source=local", wait_until="networkidle")
    expect(page.get_by_role("heading", name="Query Logs", exact=True)).to_be_visible()
    rows = page.locator("table.qlog tbody tr:not(.day)")
    expect(rows).to_have_count(12, timeout=15000)
    expect(page.locator(".summary")).to_contain_text("12 queries")
    expect(page.get_by_label("Filter by answer source")).to_contain_text("Local records")
    screenshot(page, "08-query-logs.png")
    assert_menu_shows_every_option(page, page.get_by_label("Filter by query type"), "AAAA")
    assert_menu_shows_every_option(page, page.get_by_label("Filter by answer source"), "Upstream")
    assert_menu_shows_every_option(page, page.get_by_label("Filter by response code"), "NXDOMAIN")
    # Removing a filter chip widens the result and updates the URL.
    page.get_by_role("button", name="Remove filter: Name contains").click()
    page.wait_for_url(lambda url: "name=" not in url)
    expect(rows).to_have_count(13, timeout=15000)
    # Clicking a cell filters by it.
    rows.first.locator("td.client button").click()
    page.wait_for_url(re.compile(r"client=127\.0\.0\.1"))
    assert query_of(page).get("source") == "local"
    page.get_by_role("button", name="Clear filters").click()
    page.wait_for_url(lambda url: "client=" not in url and "source=" not in url)
    href = page.get_by_role("link", name="CSV").get_attribute("href")
    assert href and href.startswith("/api/v1/queries/export?"), "CSV export link is missing"


def test_settings(page):
    page.goto(BASE + "/settings", wait_until="networkidle")
    expect(page.get_by_role("heading", name="Upstream resolvers", exact=True)).to_be_visible()
    save = page.get_by_role("button", name="Save upstreams")
    expect(save).to_be_disabled()
    assert save.locator(".animate-spin").count() == 0, "Save button must not spin at rest"
    page.get_by_label("Upstream resolver 1").fill("9.9.9.9")
    expect(save).to_be_enabled()
    assert_pointer(save)
    save.click()
    expect(page.get_by_text("Upstream resolvers saved", exact=True)).to_be_visible(timeout=15000)
    expect(save).to_be_disabled()
    assert api("GET", "/api/v1/upstreams")["data"][0] == "9.9.9.9:53"
    screenshot(page, "09-settings-upstreams.png")

    # Each section has its own address.
    page.get_by_role("link", name="Resolver cache").click()
    page.wait_for_url(re.compile(r"/settings/cache$"))
    page.get_by_role("button", name="Flush cache").click()
    page.get_by_role("dialog", name="Flush the resolver cache?").get_by_role("button", name="Flush cache").click()
    expect(page.get_by_text("Cache flushed", exact=True)).to_be_visible(timeout=15000)
    page.goto(BASE + "/settings/storage", wait_until="networkidle")
    expect(page.get_by_role("heading", name="Query log storage", exact=True)).to_be_visible()
    expect(page.get_by_text("QUILLDNS_LOG_MAX_ROWS").first).to_be_visible()

    # Retention is edited here, applies without a restart and survives a reload.
    days = page.get_by_label("Keep queries for")
    expect(days).to_have_value("7")
    save = page.get_by_role("button", name="Save retention")
    expect(save).to_be_disabled()
    page.get_by_role("group", name="Retention presets").get_by_role("button", name="30d").click()
    expect(days).to_have_value("30")
    page.get_by_label("Row limit").fill("10")
    expect(save).to_be_disabled()  # below the minimum
    page.get_by_label("Row limit").fill("250000")
    expect(save).to_be_enabled()
    save.click()
    expect(page.get_by_text("Retention saved", exact=True)).to_be_visible(timeout=15000)
    stored = api("GET", "/api/v1/system")["query_log"]
    assert (stored["retention_days"], stored["max_rows"], stored["retention_source"]) == (30, 250000, "console"), stored
    page.reload(wait_until="networkidle")
    expect(page.get_by_label("Keep queries for")).to_have_value("30")
    expect(page.get_by_text("Set here", exact=True)).to_be_visible()
    screenshot(page, "10-settings-storage.png")
    page.get_by_role("button", name="Use startup configuration").click()
    expect(page.get_by_text("Startup retention restored", exact=True)).to_be_visible(timeout=15000)
    expect(page.get_by_label("Keep queries for")).to_have_value("7")
    assert api("GET", "/api/v1/system")["query_log"]["retention_source"] == "startup"

    # Clearing asks first, and removing "older than" leaves today's queries alone.
    before = api("GET", "/api/v1/system")["query_log"]["rows"]
    assert before >= 13, before
    assert_menu_shows_every_option(page, page.get_by_label("Queries to remove"), "Older than 30 days")
    page.get_by_label("Queries to remove").click()
    page.get_by_role("option", name="Older than 30 days").click()
    page.get_by_role("button", name="Clear log…").click()
    dialog = page.get_by_role("dialog", name="Remove queries older than 30 days?")
    dialog.get_by_role("button", name="Cancel").click()
    expect(dialog).to_be_hidden()
    page.get_by_role("button", name="Clear log…").click()
    dialog.get_by_role("button", name="Remove queries").click()
    expect(page.get_by_text("Nothing to remove", exact=True)).to_be_visible(timeout=15000)
    assert api("GET", "/api/v1/system")["query_log"]["rows"] == before
    page.goto(BASE + "/settings/access", wait_until="networkidle")
    expect(page.get_by_text("Allowed client networks")).to_be_visible()

    # Unknown addresses get a real not-found page, not a blank screen.
    page.goto(BASE + "/no/such/page", wait_until="networkidle")
    expect(page.get_by_text("This page does not exist")).to_be_visible()


def test_clear_log(page):
    """Runs last: it empties the query log the other tests read."""
    page.goto(BASE + "/settings/storage", wait_until="networkidle")
    page.get_by_label("Queries to remove").click()
    page.get_by_role("option", name="Everything").click()
    page.get_by_role("button", name="Clear log…").click()
    page.get_by_role("dialog", name="Clear the whole query log?").get_by_role("button", name="Clear query log").click()
    expect(page.get_by_text(re.compile(r"^Removed \d+ queries$"))).to_be_visible(timeout=15000)
    assert api("GET", "/api/v1/system")["query_log"]["rows"] == 0
    assert api("GET", "/api/v1/queries?count=1&limit=25")["total"] == 0
    # Statistics were kept, so the dashboard still knows about the traffic.
    assert api("GET", "/api/v1/metrics/overview?window=1h")["current"]["queries"] >= 13
    expect(page.get_by_text(re.compile(r"^0 of [\d,]+ rows$"))).to_be_visible(timeout=15000)
    screenshot(page, "16-settings-cleared.png")


def test_command_palette(page):
    page.goto(BASE + "/", wait_until="networkidle")
    page.get_by_role("button", name="Search and commands").click()
    palette = page.get_by_role("dialog", name="Search and commands")
    search = palette.get_by_placeholder("Search records, pages and actions…")
    search.fill("browser.internal")
    palette.get_by_role("option", name=re.compile(r"^browser\.internal\.test")).click()
    page.wait_for_url(re.compile(r"/records\?edit="))
    expect(page.get_by_role("dialog", name="Edit record")).to_be_visible()


def test_mobile(browser, problems):
    mobile = browser.new_page(viewport={"width": 390, "height": 844}, device_scale_factor=1)
    watch(mobile, problems)
    mobile.goto(BASE, wait_until="networkidle")
    expect(mobile.get_by_role("heading", name="Overview", exact=True)).to_be_visible()
    assert_chart_geometry(mobile, 3)
    assert_no_overflow(mobile, "mobile overview")
    screenshot(mobile, "11-mobile-overview.png")
    # Navigation lives in a drawer on small screens.
    mobile.get_by_role("button", name="Open navigation").click()
    drawer = mobile.get_by_role("navigation")
    for label in ("Overview", "DNS Records", "Query Logs", "Lookup", "Settings"):
        expect(drawer.get_by_role("link", name=re.compile("^" + label))).to_be_visible()
    drawer.get_by_role("link", name=re.compile("^DNS Records")).click()
    mobile.wait_for_url(re.compile(r"/records$"))
    expect(mobile.locator("table.rtable tr.record", has_text="api")).to_be_visible()
    assert_no_overflow(mobile, "mobile records")
    screenshot(mobile, "12-mobile-records.png")
    for path, name in (("/queries", "13-mobile-queries.png"), ("/lookup?name=api.internal.test", "14-mobile-lookup.png"), ("/settings/upstreams", "15-mobile-settings.png")):
        mobile.goto(BASE + path, wait_until="networkidle")
        assert_no_overflow(mobile, "mobile " + path)
        screenshot(mobile, name)
    mobile.close()


def main():
    SHOTS.mkdir(parents=True, exist_ok=True)
    # Every page has a real address: the server answers deep links with the app, not a redirect.
    for path in ("/records", "/queries?range=7d", "/settings/upstreams"):
        with urlopen(BASE + path, timeout=15) as response:
            assert response.status == 200 and response.url == BASE + path, f"{path} was redirected to {response.url}"
            assert b'id="app"' in response.read()
    seed()
    with sync_playwright() as runner:
        browser = launch(runner)
        page = browser.new_page(viewport={"width": 1440, "height": 960}, device_scale_factor=1)
        problems = []
        watch(page, problems)
        test_overview(page)
        test_records(page)
        test_lookup(page)
        test_queries(page)
        test_settings(page)
        test_command_palette(page)
        test_mobile(browser, problems)
        test_clear_log(page)
        assert not problems, "Frontend problems: " + "; ".join(problems)
        browser.close()
    print("ok: console acceptance passed")


if __name__ == "__main__":
    main()
