/* Event budget & vendor payment tracker — the local interface.
 *
 * Every figure is worked out in the Go package behind /api; this file only
 * draws the answers. Amounts go to the server as the text that was typed and
 * come back as {minor, text}: the browser never parses, adds or formats money.
 * Everything typed is put on the page with textContent, never as markup. */
(function () {
  "use strict";

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }
  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
  function byId(id) { return document.getElementById(id); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  function api(method, path, body) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      return response.json().then(function (payload) {
        if (response.status === 409 && payload && payload.needsConfirm) return payload;
        if (!response.ok) throw new Error((payload && payload.error) || ("the tool answered " + response.status));
        return payload;
      });
    });
  }

  function query(params) {
    var parts = [];
    Object.keys(params).forEach(function (k) {
      if (params[k] === undefined || params[k] === null || params[k] === "") return;
      parts.push(encodeURIComponent(k) + "=" + encodeURIComponent(params[k]));
    });
    return parts.length ? "?" + parts.join("&") : "";
  }

  /* An exact plain decimal for refilling a form from minor units: integer
     arithmetic only, so 1234567 is "12345.67" and never 12345.669999. */
  function plain(minor) {
    if (!minor) return "";
    var whole = Math.trunc(minor / 100), part = Math.abs(minor % 100);
    return String(whole) + "." + (part < 10 ? "0" : "") + String(part);
  }

  /* Today is read from the machine at the moment it is needed, never kept. */
  function todayISO() {
    var d = new Date();
    var m = d.getMonth() + 1, day = d.getDate();
    return d.getFullYear() + "-" + (m < 10 ? "0" : "") + m + "-" + (day < 10 ? "0" : "") + day;
  }

  var state = null;       // /api/state
  var current = null;     // /api/event for the selected event
  var pendingEntry = null;

  function eventId() { return byId("event").value; }
  function windowParams(extra) {
    var p = { asOf: byId("asof").value, horizon: byId("horizon").value };
    if (extra) Object.keys(extra).forEach(function (k) { p[k] = extra[k]; });
    return p;
  }
  function eventById(id) {
    if (!state) return null;
    for (var i = 0; i < state.events.length; i++) if (state.events[i].id === id) return state.events[i];
    return null;
  }

  /* ---------- tabs ---------- */
  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));
  var shown = "due";
  function show(name) {
    shown = name;
    tabs.forEach(function (b) {
      var on = b.getAttribute("data-tab") === name;
      b.setAttribute("aria-pressed", on ? "true" : "false");
      byId("panel-" + b.getAttribute("data-tab")).hidden = !on;
    });
    flash("");
    refresh();
  }
  tabs.forEach(function (b) { b.addEventListener("click", function () { show(b.getAttribute("data-tab")); }); });

  function refresh() {
    if (shown === "due") return loadCalendar();
    if (shown === "all") return loadPortfolio();
    if (shown === "budget" || shown === "money") return loadEvent();
    if (shown === "events") return drawEventList();
  }

  /* ---------- shared bits ---------- */
  function stat(label, money, tone, sub) {
    var c = el("div", "c" + (tone ? " " + tone : ""));
    c.appendChild(el("div", "n", money && money.text !== undefined ? money.text : money));
    c.appendChild(el("div", "l", label));
    if (sub) c.appendChild(el("div", "s", sub));
    return c;
  }
  function chip(stateName) {
    var labels = { "paid": "paid", "overdue": "overdue", "due-soon": "due soon", "later": "later", "no-date": "no due date", "no-amount": "no amount" };
    var tones = { "paid": "green", "overdue": "red", "due-soon": "amber", "later": "grey", "no-date": "amber", "no-amount": "red" };
    return el("span", "chip " + (tones[stateName] || ""), labels[stateName] || stateName);
  }
  /* A table that becomes stacked label/value cards on a phone. */
  function table(headers, rows, className) {
    var wrap = el("div", "tablewrap");
    wrap.tabIndex = 0;
    var t = el("table", "stack " + (className || ""));
    var thead = el("thead"), tr = el("tr");
    headers.forEach(function (h) { tr.appendChild(el("th", h.num ? "num" : "", h.label)); });
    thead.appendChild(tr); t.appendChild(thead);
    var tbody = el("tbody");
    rows.forEach(function (cells) {
      var row = el("tr");
      if (cells.className) row.className = cells.className;
      cells.forEach(function (cell, i) {
        var td = el("td", headers[i].num ? "num" : "");
        td.setAttribute("data-label", headers[i].label);
        if (cell instanceof Node) td.appendChild(cell); else td.textContent = cell === undefined || cell === null ? "" : String(cell);
        row.appendChild(td);
      });
      tbody.appendChild(row);
    });
    t.appendChild(tbody); wrap.appendChild(t);
    return wrap;
  }
  function stackText(main, sub) {
    var f = document.createDocumentFragment();
    f.appendChild(el("span", "main", main));
    if (sub) f.appendChild(el("span", "sub2", sub));
    var s = el("span"); s.appendChild(f); return s;
  }

  /* ---------- state ---------- */
  function loadState() {
    return api("GET", "api/state").then(function (s) {
      state = s;
      byId("data-file-full").textContent = s.dataFile;
      var select = byId("event"), keep = select.value;
      clear(select);
      if (!s.events.length) {
        var o = el("option", "", "No events yet — add one under Events & data"); o.value = ""; select.appendChild(o);
      }
      s.events.forEach(function (e) {
        var o = el("option", "", e.name + (e.date ? " · " + e.date : "") + " · " + e.currency + (e.closed ? " · closed" : ""));
        o.value = e.id; select.appendChild(o);
      });
      if (keep && eventById(keep)) select.value = keep;
      setCurrencyHints();
    });
  }
  function setCurrencyHints() {
    var ev = eventById(eventId());
    var text = ev ? (ev.currency === "PHP" ? "in ₱" : "in ₹") + ", " + (ev.taxBasis === "incl" ? "incl. GST/VAT" : "excl. GST/VAT") : "";
    Array.prototype.forEach.call(document.querySelectorAll("[data-cur]"), function (n) { n.textContent = text; });
  }

  /* ---------- the payment calendar ---------- */
  function loadCalendar() {
    var params = windowParams();
    byId("due-csv").setAttribute("href", "api/calendar.csv" + query(params));
    return api("GET", "api/calendar" + query(params)).then(drawCalendar).catch(fail);
  }
  function drawCalendar(cal) {
    var verdict = byId("due-verdict"); clear(verdict);
    var tone = cal.overdue.length ? "no" : (cal.events === 0 || cal.lines === 0 || cal.noDate.length || cal.noAmount.length ? "unknown" : "yes");
    var box = el("div", "verdict " + tone);
    box.appendChild(el("p", "k", "As of " + cal.asOf + " · due soon means by " + cal.until));
    box.appendChild(el("p", "v", cal.headline));
    if (cal.estimates) box.appendChild(el("p", "sub", cal.estimates + " cost line(s) are still estimates with no contract: their amounts can move."));
    verdict.appendChild(box);

    var totals = byId("due-totals"); clear(totals);
    cal.totals.forEach(function (t) {
      totals.appendChild(stat(t.currency + " overdue", t.overdue, t.overdue.minor ? "red" : ""));
      totals.appendChild(stat(t.currency + " due by " + cal.until, t.dueSoon, t.dueSoon.minor ? "amber" : ""));
      totals.appendChild(stat(t.currency + " later", t.later, "grey"));
      totals.appendChild(stat(t.currency + " with no due date", t.noDate, t.noDate.minor ? "amber" : ""));
    });

    var body = byId("due-body"); clear(body);
    var groups = [
      ["Overdue", cal.overdue, "Nothing is past its due date among the amounts that have one."],
      ["Due by " + cal.until, cal.dueSoon, "Nothing with a due date falls in this window."],
      ["Later", cal.later, "Nothing dated after the window."],
      ["Owed, but no due date set", cal.noDate, "Every amount owed has a due date."],
      ["Cost lines with no amount entered", cal.noAmount, "Every cost line has an amount."]
    ];
    groups.forEach(function (g) {
      var h = el("h3", "sub", g[0] + " (" + g[1].length + ")");
      body.appendChild(h);
      if (!g[1].length) { body.appendChild(el("p", "empty", g[2])); return; }
      var headers = [{ label: "Due" }, { label: "Event" }, { label: "Line" }, { label: "Instalment" }, { label: "Open", num: true }, { label: "Status" }];
      body.appendChild(table(headers, g[1].map(function (it) {
        var st = el("span"); st.appendChild(chip(it.state));
        if (it.daysLate) st.appendChild(el("span", "late", " " + it.daysLate + " day(s) late"));
        if (!it.contracted) st.appendChild(el("span", "sub2", "estimate only"));
        return [it.due || "—", stackText(it.eventName, it.closed ? "event closed" : ""), stackText(it.category, it.vendor || "no vendor named"),
          it.label, it.open.text, st];
      })));
    });
  }
  byId("due-print").addEventListener("click", function () { window.print(); });

  /* ---------- all events ---------- */
  function loadPortfolio() {
    return api("GET", "api/portfolio" + query(windowParams())).then(drawPortfolio).catch(fail);
  }
  function portfolioRows(rows) {
    var headers = [{ label: "Event" }, { label: "Margin", num: true }, { label: "Billed / received", num: true },
      { label: "Owed to vendors", num: true }, { label: "Overdue", num: true }, { label: "Cash now", num: true }, { label: "Cash after due", num: true }];
    return table(headers, rows.map(function (r) {
      var margin = stackText(r.margin.text, (r.marginPct || "no client price") + (r.provisional ? " · provisional" : ""));
      var r2 = [stackText(r.name, [r.date, r.client, r.taxLabel].filter(Boolean).join(" · ")), margin,
        stackText(r.billed.text, r.received.text + " received"),
        stackText(r.vendorOpen.text, r.spendAheadOfBill.minor ? r.spendAheadOfBill.text + " paid beyond billing" : ""),
        r.overdue.text, r.cash.text, r.cashAfterDue.text];
      if (r.overdue.minor || r.cash.minor < 0) r2.className = "alert";
      return r2;
    }));
  }
  function drawPortfolio(p) {
    var totals = byId("all-totals"); clear(totals);
    if (!p.totals.length) totals.appendChild(el("p", "empty", "No running events. Add one under Events & data."));
    p.totals.forEach(function (t) {
      var h = el("h3", "sub", t.currency + " · " + t.events + " running event(s)" + (t.provisional ? " · " + t.provisional + " with a provisional margin" : ""));
      totals.appendChild(h);
      var c = el("div", "counts");
      c.appendChild(stat("Margin", t.margin, t.margin.minor < 0 ? "red" : "green", t.marginPct ? t.marginPct + " of client price" : "no client price entered"));
      c.appendChild(stat("Cash held now", t.cash, t.cash.minor < 0 ? "red" : ""));
      c.appendChild(stat("Overdue to vendors", t.overdue, t.overdue.minor ? "red" : ""));
      c.appendChild(stat("Due within " + p.horizon + " days", t.dueSoon, t.dueSoon.minor ? "amber" : ""));
      c.appendChild(stat("Cash after paying those", t.cashAfterDue, t.cashAfterDue.minor < 0 ? "red" : ""));
      c.appendChild(stat("Client still owes", t.clientOwes));
      totals.appendChild(c);
    });
    var body = byId("all-body"); clear(body);
    if (p.running.length) { body.appendChild(el("h3", "sub", "Running events")); body.appendChild(portfolioRows(p.running)); }
    body.appendChild(el("h3", "sub", "Closed events with money still open (" + p.closed.length + ")"));
    if (p.closed.length) body.appendChild(portfolioRows(p.closed));
    else body.appendChild(el("p", "empty", "No closed event has money owed either way."));
  }

  /* ---------- one event ---------- */
  function loadEvent() {
    var id = eventId();
    setCurrencyHints();
    if (!id) {
      current = null;
      drawNoEvent();
      return Promise.resolve();
    }
    return api("GET", "api/event" + query(windowParams({ id: id }))).then(function (r) {
      current = r;
      drawBudget(r.view);
      drawMoney(r);
    }).catch(fail);
  }
  function drawNoEvent() {
    ["budget-summary", "budget-lines", "money-log", "budget-warnings"].forEach(function (id) { clear(byId(id)); });
    byId("budget-summary").appendChild(el("p", "empty", "Add an event under Events & data first."));
    byId("money-log").appendChild(el("p", "empty", "Add an event under Events & data first."));
    fillLineSelect([]);
  }

  function drawBudget(v) {
    byId("budget-title").textContent = v.name + " — budget";
    var s = byId("budget-summary"); clear(s);
    s.appendChild(el("p", "hint", "Amounts in " + v.currency + ", " + v.taxLabel + ". As of " + v.asOf + "."));
    var c1 = el("div", "counts");
    c1.appendChild(stat("Client price", v.billable));
    c1.appendChild(stat("Expected cost", v.cost));
    c1.appendChild(stat("Margin" + (v.provisional ? " (provisional)" : ""), v.margin, v.margin.minor < 0 ? "red" : (v.provisional ? "amber" : "green"),
      v.marginPct ? v.marginPct : "no client price yet"));
    s.appendChild(c1);
    var c2 = el("div", "counts");
    c2.appendChild(stat("Billed to client", v.billed, "", v.unbilled.minor > 0 ? v.unbilled.text + " not yet billed" : ""));
    c2.appendChild(stat("Received from client", v.received, "", v.clientWithheld.minor ? "+ " + v.clientWithheld.text + " tax they withheld" : ""));
    c2.appendChild(stat("Paid to vendors", v.vendorSettled, v.spendAheadOfBill.minor ? "red" : "",
      v.vendorWithheld.minor ? v.vendorPaid.text + " cash + " + v.vendorWithheld.text + " tax withheld" : ""));
    c2.appendChild(stat("Cash held now", v.cash, v.cash.minor < 0 ? "red" : ""));
    c2.appendChild(stat("Cash after overdue and due soon", v.cashAfterDue, v.cashAfterDue.minor < 0 ? "red" : ""));
    s.appendChild(c2);

    var w = byId("budget-warnings"); clear(w);
    v.warnings.forEach(function (text) { w.appendChild(el("li", "", text)); });

    var host = byId("budget-lines"); clear(host);
    if (!v.lines.length) { host.appendChild(el("p", "empty", "No budget lines yet. Add the first one below.")); }
    else {
      var headers = [{ label: "Line" }, { label: "Status" }, { label: "Cost", num: true }, { label: "Paid", num: true },
        { label: "Still owed", num: true }, { label: "Client price", num: true }, { label: "Margin", num: true }, { label: "Schedule" }, { label: "" }];
      host.appendChild(table(headers, v.lines.map(function (l) {
        var name = stackText(l.category, l.noCost ? "no vendor cost" : (l.vendor || "no vendor named"));
        l.flags.forEach(function (f) { name.appendChild(el("span", "flag", f)); });
        var status = l.noCost ? "no cost" : (l.contracted ? "contracted" : "estimate");
        var sched = el("ul", "slots");
        l.slots.forEach(function (sl) {
          var li = el("li");
          li.appendChild(chip(sl.state));
          li.appendChild(el("span", "", " " + sl.label + (sl.due ? " · " + sl.due : "") + " · " + sl.open.text + " open of " + sl.amount.text +
            (sl.daysLate ? " · " + sl.daysLate + " day(s) late" : "")));
          sched.appendChild(li);
        });
        var acts = el("span", "acts");
        var edit = el("button", "", "Edit"); edit.type = "button";
        edit.setAttribute("aria-label", "Edit " + l.category);
        edit.addEventListener("click", function () { fillLineForm(l); });
        var del = el("button", "danger", "Remove"); del.type = "button";
        del.setAttribute("aria-label", "Remove " + l.category);
        del.addEventListener("click", function () { removeLine(l); });
        acts.appendChild(edit); acts.appendChild(del);
        var paid = l.withheld.minor ? stackText(l.settled.text, l.paid.text + " cash + " + l.withheld.text + " tax") : l.settled.text;
        return [name, status, l.noCost ? "—" : l.cost.text, l.noCost ? "—" : paid, l.noCost ? "—" : l.outstanding.text,
          l.clientPrice.text, l.margin.text, l.slots.length ? sched : "—", acts];
      }), "lines"));
    }
    var vendors = byId("vendor-list"); clear(vendors);
    var seen = {};
    v.lines.forEach(function (l) { if (l.vendor && !seen[l.vendor]) { seen[l.vendor] = 1; var o = el("option"); o.value = l.vendor; vendors.appendChild(o); } });
  }

  /* ---------- the line form ---------- */
  function instRow(inst) {
    var row = el("div", "instrow");
    var label = el("input"); label.type = "text"; label.placeholder = "e.g. Advance"; label.maxLength = 60; label.setAttribute("aria-label", "Instalment label");
    var due = el("input"); due.type = "date"; due.setAttribute("aria-label", "Due date");
    var amount = el("input"); amount.type = "text"; amount.inputMode = "decimal"; amount.placeholder = "amount"; amount.setAttribute("aria-label", "Instalment amount");
    var drop = el("button", "btn ghost small", "Remove"); drop.type = "button";
    drop.setAttribute("aria-label", "Remove this instalment");
    drop.addEventListener("click", function () { row.parentNode.removeChild(row); });
    if (inst) { label.value = inst.label; due.value = inst.due; amount.value = plain(inst.amountMinor); }
    [label, due, amount].forEach(function (i) { var w = el("div", "inp"); w.appendChild(i); row.appendChild(w); });
    row.appendChild(drop);
    byId("l-insts").appendChild(row);
  }
  byId("l-add-inst").addEventListener("click", function () { instRow(); });

  function syncLineToggles() {
    var noCost = byId("l-nocost").checked, contracted = byId("l-contracted").checked;
    byId("l-contracted").disabled = noCost;
    byId("l-vendor").disabled = noCost;
    byId("l-estimate").disabled = noCost;
    byId("l-contract").disabled = noCost || !contracted;
    byId("l-insts-box").hidden = noCost;
    // A value typed for a state that no longer applies is cleared, not kept hidden.
    if (noCost) { byId("l-contracted").checked = false; byId("l-vendor").value = ""; byId("l-estimate").value = ""; byId("l-contract").value = ""; clear(byId("l-insts")); }
    if (!contracted) byId("l-contract").value = "";
  }
  byId("l-nocost").addEventListener("change", syncLineToggles);
  byId("l-contracted").addEventListener("change", syncLineToggles);

  function clearLineForm() {
    byId("line-form").reset();
    byId("l-id").value = "";
    clear(byId("l-insts"));
    clear(byId("l-history"));
    byId("line-form-title").textContent = "Add a budget line";
    syncLineToggles();
  }
  byId("l-clear").addEventListener("click", clearLineForm);

  function fillLineForm(l) {
    clearLineForm();
    byId("l-id").value = l.id;
    byId("l-category").value = l.category;
    byId("l-vendor").value = l.vendor;
    byId("l-nocost").checked = l.noCost;
    byId("l-contracted").checked = l.contracted;
    syncLineToggles();
    byId("l-estimate").value = plain(l.estimateMinor);
    byId("l-contract").value = plain(l.contractMinor);
    byId("l-client").value = plain(l.clientPriceMinor);
    l.installments.forEach(instRow);
    byId("line-form-title").textContent = "Edit " + l.category;
    var h = byId("l-history");
    h.appendChild(el("h4", "", "Changes to this line"));
    var ul = el("ul", "history");
    l.history.forEach(function (c) { ul.appendChild(el("li", "", c.at.slice(0, 16).replace("T", " ") + " — " + c.what)); });
    h.appendChild(ul);
    byId("l-category").focus();
  }

  byId("line-form").addEventListener("submit", function (e) {
    e.preventDefault();
    if (!eventId()) return flash("Add an event first, under Events & data.", "bad");
    var insts = Array.prototype.map.call(byId("l-insts").querySelectorAll(".instrow"), function (row) {
      var inputs = row.querySelectorAll("input");
      return { label: inputs[0].value, due: inputs[1].value, amount: inputs[2].value };
    });
    var body = { id: byId("l-id").value, eventId: eventId(), category: byId("l-category").value, vendor: byId("l-vendor").value,
      noCost: byId("l-nocost").checked, estimate: byId("l-estimate").value, contracted: byId("l-contracted").checked,
      contract: byId("l-contract").value, clientPrice: byId("l-client").value, installments: insts };
    api("PUT", "api/line", body).then(function (r) {
      clearLineForm();
      flash(r.warnings.length ? "Saved. " + r.warnings.join(" ") : "Saved " + r.line.category + ".", r.warnings.length ? "bad" : "ok");
      return loadEvent();
    }).catch(fail);
  });

  function removeLine(l) {
    if (!window.confirm("Remove the " + l.category + " line? This is only allowed while no money is recorded against it.")) return;
    api("DELETE", "api/line" + query({ id: l.id })).then(function () { flash("Removed " + l.category + ".", "ok"); return loadEvent(); }).catch(fail);
  }

  /* ---------- money ---------- */
  function fillLineSelect(lines) {
    var select = byId("m-line"), keep = select.value;
    clear(select);
    var none = el("option", "", "Choose a line"); none.value = ""; select.appendChild(none);
    lines.forEach(function (l) {
      if (l.noCost) return;
      var o = el("option", "", l.category + (l.vendor ? " · " + l.vendor : "") + " · " + l.outstanding.text + " owed");
      o.value = l.id; select.appendChild(o);
    });
    select.value = keep;
    if (select.value !== keep) select.value = "";
  }
  function syncKind() {
    var kind = byId("m-kind").value;
    byId("m-line-field").hidden = kind !== "vendor_payment";
    byId("m-withheld-field").hidden = kind === "client_invoice";
    if (kind === "client_invoice") byId("m-withheld").value = "";
    var words = { vendor_payment: "Cash paid", client_invoice: "Amount billed", client_receipt: "Cash received" };
    byId("m-amount-label").firstChild.textContent = words[kind] + " ";
    dropConfirm();
  }
  byId("m-kind").addEventListener("change", syncKind);
  byId("m-today").addEventListener("click", function () { byId("m-date").value = todayISO(); });
  ["m-line", "m-date", "m-amount", "m-withheld"].forEach(function (id) { byId(id).addEventListener("input", dropConfirm); });

  function dropConfirm() { pendingEntry = null; var c = byId("m-confirm"); clear(c); c.hidden = true; }

  function entryBody(confirm) {
    return { kind: byId("m-kind").value, eventId: eventId(), lineId: byId("m-kind").value === "vendor_payment" ? byId("m-line").value : "",
      date: byId("m-date").value, amount: byId("m-amount").value, withheld: byId("m-withheld").value, ref: byId("m-ref").value, confirm: !!confirm };
  }
  function sendEntry(body) {
    return api("POST", "api/entry", body).then(function (r) {
      if (r.needsConfirm) {
        pendingEntry = body;
        var c = byId("m-confirm"); clear(c); c.hidden = false;
        c.appendChild(el("p", "k", "Not saved yet — check this first:"));
        var ul = el("ul", "warnlist"); r.warnings.forEach(function (w) { ul.appendChild(el("li", "", w)); }); c.appendChild(ul);
        var yes = el("button", "btn primary", "Save it anyway"); yes.type = "button";
        yes.addEventListener("click", function () { var b = pendingEntry; b.confirm = true; sendEntry(b); });
        var no = el("button", "btn ghost", "Cancel"); no.type = "button";
        no.addEventListener("click", dropConfirm);
        var row = el("div", "btnrow"); row.appendChild(yes); row.appendChild(no); c.appendChild(row);
        flash("");
        return;
      }
      dropConfirm();
      byId("m-amount").value = ""; byId("m-withheld").value = ""; byId("m-ref").value = "";
      flash("Recorded " + r.entry.id + (r.warnings.length ? " (with your confirmation)." : "."), "ok");
      return loadEvent();
    }).catch(fail);
  }
  byId("money-form").addEventListener("submit", function (e) {
    e.preventDefault();
    if (!eventId()) return flash("Add an event first, under Events & data.", "bad");
    sendEntry(entryBody(false));
  });

  function drawMoney(r) {
    byId("money-title").textContent = r.view.name + " — money in and out";
    fillLineSelect(r.view.lines);
    var host = byId("money-log"); clear(host);
    if (!r.log.length) { host.appendChild(el("p", "empty", "Nothing recorded on this event yet.")); return; }
    var headers = [{ label: "Entry" }, { label: "Date" }, { label: "What" }, { label: "Amount", num: true }, { label: "Tax withheld", num: true },
      { label: "Reference" }, { label: "Recorded" }, { label: "" }];
    host.appendChild(table(headers, r.log.map(function (e) {
      var what = stackText(e.kindLabel, e.kind === "void" ? "voids " + e.voids + ": " + e.reason : e.line);
      var act = el("span", "acts");
      if (e.voidedBy) act.appendChild(el("span", "chip red", "voided by " + e.voidedBy));
      else if (e.kind !== "void") {
        var b = el("button", "danger", "Void"); b.type = "button";
        b.setAttribute("aria-label", "Void entry " + e.id);
        b.addEventListener("click", function () { askVoid(act, e); });
        act.appendChild(b);
      }
      var row = [e.id, e.date, what, e.kind === "void" ? "—" : e.amount.text, e.withheld.minor ? e.withheld.text : "—", e.ref || "—",
        e.recordedAt.slice(0, 16).replace("T", " "), act];
      if (e.voidedBy || e.kind === "void") row.className = "voided";
      return row;
    }), "log"));
  }
  function askVoid(host, e) {
    clear(host);
    var reason = el("input"); reason.type = "text"; reason.placeholder = "why it is wrong"; reason.setAttribute("aria-label", "Reason for voiding " + e.id);
    var go = el("button", "danger", "Void it"); go.type = "button";
    go.addEventListener("click", function () {
      api("POST", "api/void", { id: e.id, reason: reason.value }).then(function () {
        flash("Voided " + e.id + ". Record the correct entry if one is needed.", "ok"); return loadEvent();
      }).catch(fail);
    });
    host.appendChild(reason); host.appendChild(go);
    reason.focus();
  }

  /* ---------- events ---------- */
  function clearEventForm() {
    byId("event-form").reset(); byId("e-id").value = "";
    byId("e-currency").disabled = false; byId("e-tax").disabled = false;
    byId("e-save").textContent = "Save event";
  }
  byId("e-clear").addEventListener("click", clearEventForm);
  byId("event-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var body = { id: byId("e-id").value, name: byId("e-name").value, client: byId("e-client").value, date: byId("e-date").value,
      currency: byId("e-currency").value, taxBasis: byId("e-tax").value, closed: byId("e-closed").checked };
    api("PUT", "api/event", body).then(function (saved) {
      clearEventForm();
      flash("Saved " + saved.name + ".", "ok");
      return loadState().then(function () { byId("event").value = saved.id; setCurrencyHints(); drawEventList(); });
    }).catch(fail);
  });
  function drawEventList() {
    var host = byId("event-list"); clear(host);
    if (!state || !state.events.length) { host.appendChild(el("p", "empty", "No events yet.")); return; }
    var headers = [{ label: "Event" }, { label: "Date" }, { label: "Currency" }, { label: "Amounts" }, { label: "State" }, { label: "" }];
    host.appendChild(table(headers, state.events.map(function (ev) {
      var acts = el("span", "acts");
      var edit = el("button", "", "Edit"); edit.type = "button"; edit.setAttribute("aria-label", "Edit " + ev.name);
      edit.addEventListener("click", function () {
        byId("e-id").value = ev.id; byId("e-name").value = ev.name; byId("e-client").value = ev.client; byId("e-date").value = ev.date;
        byId("e-currency").value = ev.currency; byId("e-tax").value = ev.taxBasis; byId("e-closed").checked = ev.closed;
        byId("e-save").textContent = "Save changes"; byId("e-name").focus();
      });
      var del = el("button", "danger", "Delete"); del.type = "button"; del.setAttribute("aria-label", "Delete " + ev.name);
      del.addEventListener("click", function () {
        if (!window.confirm("Delete " + ev.name + "? Only an event with nothing on it can be deleted.")) return;
        api("DELETE", "api/event" + query({ id: ev.id })).then(function () { flash("Deleted " + ev.name + ".", "ok"); return loadState().then(drawEventList); }).catch(fail);
      });
      acts.appendChild(edit); acts.appendChild(del);
      return [stackText(ev.name, ev.client), ev.date || "—", ev.currency, ev.taxBasis === "incl" ? "incl. GST/VAT" : "excl. GST/VAT", ev.closed ? "closed" : "running", acts];
    })));
  }

  /* ---------- top controls ---------- */
  byId("event").addEventListener("change", function () { clearLineForm(); dropConfirm(); byId("m-line").value = ""; refresh(); });
  byId("asof").addEventListener("change", refresh);
  byId("horizon").addEventListener("change", refresh);

  syncKind();
  syncLineToggles();
  loadState().then(refresh).catch(fail);
})();
