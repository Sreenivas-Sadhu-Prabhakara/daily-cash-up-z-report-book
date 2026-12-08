/* Daily Cash-Up & Z-Report Book — the local interface.
 *
 * Every rule lives in the Go package behind /api. This file sends what was
 * typed and draws the answers; it does no money arithmetic of its own except
 * the per-row "count × note" readout, which it does in integer minor units.
 *
 * Everything is built with createElement and textContent, never innerHTML:
 * a note or a name is whatever was typed and goes into the page as text. */
(function () {
  "use strict";

  /* ---------- helpers ---------- */

  function byId(id) { return document.getElementById(id); }
  function el(tag, className, text) {
    var n = document.createElement(tag);
    if (className) n.className = className;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }
  function clear(n) { while (n.firstChild) n.removeChild(n.firstChild); }
  function td(text, cls) { return el("td", cls, text); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }

  function api(method, path, body) {
    var opts = { method: method, headers: {} };
    if (body !== undefined) {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(body);
    }
    return fetch(path, opts).then(function (res) {
      return res.json().then(function (payload) {
        if (!res.ok) throw new Error((payload && payload.error) || ("the tool returned " + res.status));
        return payload;
      });
    });
  }

  // Minor units from a decimal string, without floats. Display only.
  function toMinor(s) {
    var m = /^(-?)(\d*)(?:\.(\d{0,2}))?$/.exec(String(s || "0").replace(/,/g, "").trim());
    if (!m) return 0;
    var frac = ((m[3] || "") + "00").slice(0, 2);
    var v = parseInt(m[2] || "0", 10) * 100 + parseInt(frac, 10);
    return m[1] ? -v : v;
  }
  function fromMinor(v) {
    var neg = v < 0; v = Math.abs(v);
    var cents = String(v % 100); if (cents.length < 2) cents = "0" + cents;
    return (neg ? "-" : "") + Math.floor(v / 100) + "." + cents;
  }
  // Group the major part for reading: Indian lakh grouping in IN, thousands in PH.
  function fmt(s) {
    if (s === undefined || s === null) return "";
    var str = String(s), neg = str.charAt(0) === "-";
    if (neg) str = str.slice(1);
    var parts = str.split("."), whole = parts[0], out;
    if (state.settings && state.settings.market === "IN" && whole.length > 3) {
      var last3 = whole.slice(-3), rest = whole.slice(0, -3);
      out = rest.replace(/\B(?=(\d{2})+(?!\d))/g, ",") + "," + last3;
    } else {
      out = whole.replace(/\B(?=(\d{3})+(?!\d))/g, ",");
    }
    return (neg ? "-" : "") + state.currency + out + (parts[1] ? "." + parts[1] : "");
  }
  function blankZero(s) { return (s === "0.00" || s === 0 || s === undefined) ? "" : String(s); }

  function chip(text, tone) { return el("span", "chip " + (tone || ""), text); }
  function stateTone(s) {
    return { balanced: "green", matched: "green", counted: "green", final: "green", short: "red", mismatch: "red",
      over: "amber", unverified: "", draft: "amber", "not-counted": "amber" }[s] || "";
  }

  var state = { settings: null, currency: "₹", today: "", close: null, recon: null, stored: false, timer: null };

  /* ---------- tabs ---------- */

  var tabs = document.querySelectorAll("[data-tab]");
  function showTab(name) {
    tabs.forEach(function (b) { b.setAttribute("aria-pressed", String(b.getAttribute("data-tab") === name)); });
    ["close", "days", "z", "month", "var", "settings"].forEach(function (p) { byId("panel-" + p).hidden = p !== name; });
    flash("");
    if (name === "days") loadState().then(drawDays);
    if (name === "z") loadZ();
    if (name === "month") loadMonth();
    if (name === "var") loadVariances();
    if (name === "settings") drawSettings();
  }
  tabs.forEach(function (b) { b.addEventListener("click", function () { showTab(b.getAttribute("data-tab")); }); });

  /* ---------- state ---------- */

  function loadState() {
    return api("GET", "/api/state").then(function (s) {
      state.settings = s.settings; state.currency = s.currency; state.today = s.today; state.days = s.days;
      byId("data-file").textContent = s.dataFile;
      byId("data-file-full").textContent = s.dataFile;
      return s;
    });
  }

  /* ---------- close the day ---------- */

  function isFinal() { return state.close && state.close.status === "final"; }

  function loadDay(date) {
    var pending = state.timer && !isFinal();
    clearTimeout(state.timer); state.timer = null;
    return (pending ? save() : Promise.resolve()).then(function () { return api("GET", "/api/close?date=" + encodeURIComponent(date)); }).then(applyClose, function (e) { flash(e.message, "bad"); });
  }

  function applyClose(resp) {
    state.close = resp.close; state.recon = resp.recon; state.stored = resp.stored; state.previous = resp.previous;
    fillInputs();
    drawRows();
    drawRecon();
  }

  function fillInputs() {
    var c = state.close;
    document.querySelectorAll("#panel-close [data-money]").forEach(function (i) { i.value = blankZero(c[i.getAttribute("data-money")]); });
    document.querySelectorAll("#panel-close [data-int]").forEach(function (i) { var v = c[i.getAttribute("data-int")]; i.value = v ? String(v) : ""; });
    document.querySelectorAll("#panel-close [data-text]").forEach(function (i) { i.value = c[i.getAttribute("data-text")] || ""; });
    byId("f-counted").checked = !!c.counted;
  }

  function lockInputs() {
    var final = isFinal();
    document.querySelectorAll("#panel-close input, #panel-close select, #panel-close .rowbtn").forEach(function (i) {
      if (i.id === "day" || i.hasAttribute("data-after-final")) return;
      i.disabled = final;
    });
    byId("add-move").disabled = final;
  }

  function moneyInput(value, label, onChange, afterFinal) {
    var i = el("input"); i.type = "text"; i.inputMode = "decimal"; i.value = value; i.setAttribute("aria-label", label);
    if (afterFinal) i.setAttribute("data-after-final", "");
    i.addEventListener("input", onChange);
    return i;
  }

  function drawRows() {
    var c = state.close, s = state.settings;

    var taxBody = byId("tax-rows"); clear(taxBody);
    var taxes = {}; (c.taxes || []).forEach(function (t) { taxes[t.class] = t; });
    c.taxes = s.taxClasses.map(function (cl) { return taxes[cl.code] || { class: cl.code, taxable: "0.00", tax: "0.00" }; });
    c.taxes.forEach(function (t) {
      var cl = s.taxClasses.filter(function (x) { return x.code === t.class; })[0];
      var tr = el("tr");
      tr.appendChild(td(cl.label));
      var a = el("td", "num"); a.appendChild(moneyInput(blankZero(t.taxable), cl.label + " taxable value", function (e) { t.taxable = e.target.value || "0"; changed(); })); tr.appendChild(a);
      var b = el("td", "num");
      if (cl.rateBP > 0) b.appendChild(moneyInput(blankZero(t.tax), cl.label + " tax", function (e) { t.tax = e.target.value || "0"; changed(); }));
      else b.textContent = "—";
      tr.appendChild(b);
      var ck = el("td", "num"); ck.setAttribute("data-taxcheck", t.class); tr.appendChild(ck);
      taxBody.appendChild(tr);
    });

    var tBody = byId("tender-rows"); clear(tBody);
    var lines = {}; (c.tenders || []).forEach(function (t) { lines[t.tender] = t; });
    c.tenders = s.tenders.map(function (t) { return lines[t.code] || { tender: t.code, pos: "0.00" }; });
    c.tenders.forEach(function (line) {
      var t = s.tenders.filter(function (x) { return x.code === line.tender; })[0];
      var tr = el("tr");
      tr.appendChild(td(t.label));
      var a = el("td", "num"); a.appendChild(moneyInput(blankZero(line.pos), t.label + " POS amount", function (e) { line.pos = e.target.value || "0"; changed(); })); tr.appendChild(a);
      var b = el("td", "num"), n = el("td");
      if (t.kind === "cash") {
        b.textContent = "counted below";
        b.className = "num muted";
      } else {
        b.appendChild(moneyInput(line.statement === undefined || line.statement === null ? "" : line.statement, t.label + " statement amount", function (e) {
          line.statement = e.target.value.trim() === "" ? null : e.target.value; statementChanged(line);
        }, true));
        var note = el("input"); note.type = "text"; note.maxLength = 200; note.value = line.note || "";
        note.setAttribute("aria-label", t.label + " note"); note.setAttribute("data-after-final", "");
        note.addEventListener("input", function (e) { line.note = e.target.value; statementChanged(line); });
        n.appendChild(note);
      }
      tr.appendChild(b);
      var d = el("td", "num"); d.setAttribute("data-tenderdiff", line.tender); tr.appendChild(d);
      tr.appendChild(n);
      tBody.appendChild(tr);
    });

    var dBody = byId("denom-rows"); clear(dBody);
    var counts = {}; (c.count || []).forEach(function (d) { counts[d.value] = d.count; });
    c.count = s.denominations.map(function (v) { return { value: v, count: counts[v] || 0 }; });
    c.count.forEach(function (d) {
      var tr = el("tr");
      tr.appendChild(td(fmt(d.value)));
      var a = el("td", "num"), i = el("input");
      i.type = "text"; i.inputMode = "numeric"; i.value = d.count ? String(d.count) : ""; i.setAttribute("aria-label", "Count of " + fmt(d.value));
      var sub = td("", "num");
      function paint() { sub.textContent = d.count ? fmt(fromMinor(toMinor(d.value) * d.count)) : ""; }
      i.addEventListener("input", function () {
        var n = parseInt(i.value, 10); d.count = isNaN(n) ? 0 : n;
        paint(); changed();
      });
      paint();
      a.appendChild(i); tr.appendChild(a); tr.appendChild(sub);
      dBody.appendChild(tr);
    });

    drawMoves();
    lockInputs();
  }

  var moveKinds = [["paidout", "Paid out (expense)"], ["refund", "Cash refund"], ["drop", "Drop to safe / bank"], ["paidin", "Paid in (top-up)"]];

  function drawMoves() {
    var box = byId("move-rows"); clear(box);
    var c = state.close; c.moves = c.moves || [];
    if (!c.moves.length) box.appendChild(el("p", "empty", "No cash left or entered the drawer other than sales."));
    c.moves.forEach(function (m, idx) {
      var row = el("div", "moverow");
      var sel = el("select"); sel.setAttribute("aria-label", "Kind");
      moveKinds.forEach(function (k) { var o = el("option", null, k[1]); o.value = k[0]; sel.appendChild(o); });
      sel.value = m.kind; sel.addEventListener("change", function () { m.kind = sel.value; changed(); });
      var desc = el("input"); desc.type = "text"; desc.placeholder = "What for"; desc.value = m.description || ""; desc.setAttribute("aria-label", "Description");
      desc.addEventListener("input", function () { m.description = desc.value; changed(); });
      var amt = moneyInput(blankZero(m.amount), "Amount", function (e) { m.amount = e.target.value || "0"; changed(); });
      var rm = el("button", "btn ghost rowbtn", "Remove"); rm.type = "button";
      rm.addEventListener("click", function () { c.moves.splice(idx, 1); drawMoves(); lockInputs(); changed(); });
      row.appendChild(sel); row.appendChild(desc); row.appendChild(amt); row.appendChild(rm);
      box.appendChild(row);
    });
  }

  byId("add-move").addEventListener("click", function () {
    state.close.moves = state.close.moves || [];
    state.close.moves.push({ kind: "paidout", description: "", amount: "0" });
    drawMoves(); lockInputs();
  });

  document.querySelectorAll("#panel-close [data-money], #panel-close [data-int], #panel-close [data-text]").forEach(function (i) {
    i.addEventListener("input", function () {
      var c = state.close;
      if (i.hasAttribute("data-money")) c[i.getAttribute("data-money")] = i.value.trim() || "0";
      else if (i.hasAttribute("data-int")) { var n = parseInt(i.value, 10); c[i.getAttribute("data-int")] = isNaN(n) ? 0 : n; }
      else c[i.getAttribute("data-text")] = i.value;
      changed();
    });
  });
  byId("f-counted").addEventListener("change", function (e) { state.close.counted = e.target.checked; changed(); });

  function changed() {
    if (isFinal()) return;
    clearTimeout(state.timer);
    state.timer = setTimeout(save, 450);
  }

  function payload() {
    var c = JSON.parse(JSON.stringify(state.close));
    delete c.history; delete c.status;
    c.moves = (c.moves || []).filter(function (m) { return toMinor(m.amount) !== 0 || (m.description || "").trim(); });
    return c;
  }

  function save() {
    state.timer = null;
    return api("PUT", "/api/close", payload()).then(function (resp) {
      state.close.status = resp.close.status; state.close.history = resp.close.history;
      state.recon = resp.recon; state.stored = true;
      flash("");
      drawRecon();
    }, function (e) { flash("Not saved: " + e.message, "bad"); });
  }

  function statementChanged(line) {
    if (!isFinal()) { changed(); return; }
    clearTimeout(state.timer);
    state.timer = setTimeout(function () {
      api("PUT", "/api/statement", { date: state.close.date, tender: line.tender, statement: line.statement === undefined ? null : line.statement, note: line.note || "" })
        .then(function (resp) { state.recon = resp.recon; state.close.history = resp.close.history; flash(""); drawRecon(); },
              function (e) { flash("Not saved: " + e.message, "bad"); });
    }, 450);
  }

  function drawRecon() {
    var r = state.recon, c = state.close;
    byId("o-net").textContent = fmt(r.netSales);
    byId("o-tender-total").textContent = fmt(r.tenderTotal);
    var tie = byId("o-tender-tie"); clear(tie);
    if (r.tenderTotal === r.netSales) tie.appendChild(chip("ties to net sales", "green"));
    else tie.appendChild(chip("does not tie to net sales " + fmt(r.netSales), "red"));

    r.taxLines.forEach(function (t) {
      var cell = document.querySelector('[data-taxcheck="' + t["class"] + '"]'); if (!cell) return;
      clear(cell);
      if (t.rateBP === 0) return;
      if (t.taxable === "0.00" && t.tax === "0.00") return;
      cell.appendChild(chip(t.ok ? "ok" : "expected " + fmt(t.expected), t.ok ? "green" : "amber"));
    });
    r.tenders.forEach(function (t) {
      var cell = document.querySelector('[data-tenderdiff="' + t.tender + '"]'); if (!cell) return;
      clear(cell);
      if (t.state === "mismatch") cell.appendChild(chip(fmt(t.diff), "red"));
      else if (t.state === "matched") cell.appendChild(chip("matched", "green"));
      else if (t.state === "unverified" && t.pos !== "0.00") cell.appendChild(chip("awaiting statement"));
    });

    byId("o-deposit").textContent = c.counted ? fmt(r.deposit) : "—";
    var v = byId("o-variance"), sub = byId("o-variance-sub"), box = byId("result");
    box.className = "result-primary " + r.cashState;
    if (r.cashState === "not-counted") { v.textContent = "Not counted yet"; sub.textContent = "Expected in the drawer: " + fmt(r.expectedCash); }
    else {
      v.textContent = (r.variance.charAt(0) === "-" ? "Short " : r.variance === "0.00" ? "" : "Over ") + fmt(r.variance.replace(/^-/, ""));
      sub.textContent = "Expected " + fmt(r.expectedCash) + " · counted " + fmt(r.countedCash) + " · " + r.cashState;
    }

    var tb = byId("cash-table").tBodies[0]; clear(tb);
    [["Opening float", c.openingFloat], ["+ Cash sales", r.cashSales], ["+ Paid in", r.paidIns], ["− Paid out", r.paidOuts],
     ["− Cash refunds", r.refunds], ["− Drops to safe / bank", r.drops], ["Expected in drawer", r.expectedCash], ["Counted", r.countedCash]].forEach(function (row, i) {
      if (row[0] === "+ Paid in" && row[1] === "0.00") return;
      var tr = el("tr", i >= 6 ? "total" : "sub"); tr.appendChild(td(row[0])); tr.appendChild(td(fmt(row[1]), "num")); tb.appendChild(tr);
    });

    var ul = byId("checks"); clear(ul);
    if (!r.checks.length) ul.appendChild(el("li", "ok", "Everything ties."));
    r.checks.forEach(function (ch) { ul.appendChild(el("li", ch.level, ch.message)); });

    var ds = byId("day-state"); clear(ds);
    ds.appendChild(chip(state.stored ? c.status : "not saved yet", state.stored ? stateTone(c.status) : ""));
    if (state.previous) ds.appendChild(el("span", "muted", " carried forward from " + state.previous));

    byId("finalise").hidden = isFinal();
    byId("finalise").disabled = !r.canFinalise || !state.stored;
    byId("reopen").hidden = !isFinal();
    byId("delete").hidden = isFinal() || !state.stored;
    byId("show-z").disabled = !state.stored;

    var h = byId("history"); clear(h);
    (c.history || []).forEach(function (e) { h.appendChild(el("li", null, e.at.replace("T", " ").slice(0, 16) + " — " + e.what)); });
  }

  byId("day").addEventListener("change", function (e) { if (e.target.value) loadDay(e.target.value); });

  byId("finalise").addEventListener("click", function () {
    clearTimeout(state.timer);
    save().then(function () {
      return api("POST", "/api/finalise?date=" + state.close.date + "&by=" + encodeURIComponent(state.close.manager || ""));
    }).then(function (resp) { applyClose(resp); flash("Day finalised. It now appears in the monthly sales book.", "ok"); },
            function (e) { flash(e.message, "bad"); });
  });
  byId("reopen").addEventListener("click", function () {
    var reason = window.prompt("Why is this finalised day being reopened? The reason is kept in its history.");
    if (!reason) return;
    api("POST", "/api/reopen", { date: state.close.date, reason: reason }).then(function (resp) { applyClose(resp); flash("Reopened. Finalise again when done.", "ok"); },
      function (e) { flash(e.message, "bad"); });
  });
  byId("delete").addEventListener("click", function () {
    if (!window.confirm("Delete the draft for " + state.close.date + "?")) return;
    api("DELETE", "/api/close?date=" + state.close.date).then(function (resp) { applyClose(resp); flash("Draft deleted.", "ok"); },
      function (e) { flash(e.message, "bad"); });
  });
  byId("show-z").addEventListener("click", function () { byId("z-day").value = state.close.date; showTab("z"); });

  /* ---------- all days ---------- */

  function drawDays() {
    var tb = byId("days-rows"); clear(tb);
    if (!state.days.length) { var tr0 = el("tr"); var c0 = td("No days recorded yet."); c0.colSpan = 7; tr0.appendChild(c0); tb.appendChild(tr0); return; }
    state.days.forEach(function (d) {
      var tr = el("tr");
      tr.appendChild(td(d.date));
      var s = el("td"); s.appendChild(chip(d.status, stateTone(d.status))); tr.appendChild(s);
      tr.appendChild(td(d.cashier));
      tr.appendChild(td(fmt(d.netSales), "num"));
      var v = td(d.cashState === "not-counted" ? "not counted" : fmt(d.variance), "num");
      if (d.cashState === "short") v.className += " neg";
      tr.appendChild(v);
      var ck = el("td");
      if (d.errors) ck.appendChild(chip(d.errors + " to fix", "red"));
      if (d.warnings) ck.appendChild(chip(d.warnings + " warning" + (d.warnings > 1 ? "s" : ""), "amber"));
      if (!d.errors && !d.warnings) ck.appendChild(chip("clean", "green"));
      tr.appendChild(ck);
      var open = el("td"), b = el("button", "btn ghost rowbtn", "Open"); b.type = "button";
      b.addEventListener("click", function () { byId("day").value = d.date; loadDay(d.date); showTab("close"); });
      open.appendChild(b); tr.appendChild(open);
      tb.appendChild(tr);
    });
  }

  /* ---------- z-report ---------- */

  function loadZ() {
    var d = byId("z-day").value || (state.close && state.close.date) || state.today;
    byId("z-day").value = d;
    byId("z-txt").href = "/api/zreport.txt?date=" + d;
    api("GET", "/api/close?date=" + d).then(function (resp) {
      if (!resp.stored) throw new Error("Nothing is saved for " + d + " yet. Close the day first.");
      return fetch("/api/zreport.txt?date=" + d).then(function (r) { return r.text(); });
    }).then(function (text) { byId("z-text").textContent = text; },
            function (e) { byId("z-text").textContent = ""; flash(e.message, "bad"); });
  }
  byId("z-day").addEventListener("change", loadZ);
  byId("z-print").addEventListener("click", function () { window.print(); });

  /* ---------- month ---------- */

  function loadMonth() {
    var mi = byId("m-month");
    if (!/^\d{4}-\d{2}$/.test(mi.value)) mi.value = state.today.slice(0, 7);
    byId("m-csv").href = "/api/month.csv?month=" + mi.value;
    api("GET", "/api/month?month=" + mi.value).then(drawMonth, function (e) { flash(e.message, "bad"); });
  }
  byId("m-month").addEventListener("change", loadMonth);
  byId("m-print").addEventListener("click", function () { window.print(); });

  function drawMonth(mb) {
    var t = byId("m-table"), head = t.tHead, body = t.tBodies[0], foot = t.tFoot;
    clear(head); clear(body); clear(foot);
    var cols = [["Date", function (r) { return r.date; }], ["Z", function (r) { return r.zNumber || ""; }],
      ["Invoices", function (r) { return r.firstInvoice ? r.firstInvoice + "–" + r.lastInvoice : ""; }],
      ["Gross", function (r) { return fmt(r.grossSales); }, 1], ["Disc.", function (r) { return fmt(r.discounts); }, 1],
      ["Net", function (r) { return fmt(r.netSales); }, 1]];
    mb.taxClasses.forEach(function (c) {
      cols.push([c.label + " taxable", function (r) { return fmt(r.taxable[c.code] || "0.00"); }, 1]);
      if (c.rateBP > 0) cols.push([c.label + " tax", function (r) { return fmt(r.tax[c.code] || "0.00"); }, 1]);
    });
    mb.tenders.forEach(function (tn) { cols.push([tn.label, function (r) { return fmt(r.tenders[tn.code] || "0.00"); }, 1]); });
    cols.push(["Cash var.", function (r) { return fmt(r.variance); }, 1]);
    var hr = el("tr"); cols.forEach(function (c) { hr.appendChild(el("th", c[2] ? "num" : null, c[0])); }); head.appendChild(hr);
    if (!mb.rows.length) { var e = el("tr"), ec = td("No finalised days in " + mb.month + "."); ec.colSpan = cols.length; e.appendChild(ec); body.appendChild(e); }
    mb.rows.forEach(function (r) { var tr = el("tr"); cols.forEach(function (c) { tr.appendChild(td(c[1](r), c[2] ? "num" : null)); }); body.appendChild(tr); });
    var fr = el("tr", "total"); cols.forEach(function (c, i) { fr.appendChild(td(i === 0 ? "Total" : i === 1 ? "" : c[1](mb.totals), c[2] ? "num" : null)); }); foot.appendChild(fr);

    var notes = byId("m-notes"); clear(notes);
    function note(text) { notes.appendChild(el("p", "note", text)); }
    if (mb.drafts.length) note("Still in draft, not in the totals: " + mb.drafts.join(", ") + ".");
    if (mb.missingDays.length) note("No close recorded for " + mb.missingDays.length + " day(s): " + mb.missingDays.join(", ") + ". If the shop was shut on those days, ignore this; every trading day needs a close.");
    if (mb.unverified) note(mb.unverified + " non-cash tender line(s) not yet matched to a statement.");
    mb.tenders.forEach(function (tn) { var k = tn.code; if (mb.mismatched[k] === undefined) return; note("Statement differences on " + tn.label + " this month: " + fmt(mb.mismatched[k]) + "."); });
  }

  /* ---------- variance log ---------- */

  function loadVariances() {
    var from = byId("v-from"), to = byId("v-to");
    if (!to.value) to.value = state.today;
    if (!from.value) from.value = state.today.slice(0, 8) + "01";
    api("GET", "/api/variances?from=" + from.value + "&to=" + to.value + "&threshold=" + encodeURIComponent(byId("v-threshold").value))
      .then(drawVariances, function (e) { flash(e.message, "bad"); });
  }
  ["v-from", "v-to", "v-threshold"].forEach(function (id) { byId(id).addEventListener("change", loadVariances); });

  function drawVariances(log) {
    var counts = byId("v-counts"); clear(counts);
    [[log.closesInRange, "days in range", "grey"], [fmt(log.netCash), "net cash variance", log.netCash.charAt(0) === "-" ? "red" : "green"],
     [fmt(log.netTenders), "net statement difference", log.netTenders === "0.00" ? "green" : "amber"],
     [log.unexplained, "unexplained", log.unexplained ? "red" : "green"]].forEach(function (c) {
      var d = el("div", "c " + c[2]); d.appendChild(el("div", "n", c[0])); d.appendChild(el("div", "l", c[1])); counts.appendChild(d);
    });
    var cb = byId("v-cashiers"); clear(cb);
    log.cashiers.forEach(function (s) {
      var tr = el("tr", s.flagged ? "flagged" : null);
      var name = el("td", null, s.cashier);
      if (s.flagged) { name.appendChild(document.createTextNode(" ")); name.appendChild(chip("short " + s.shorts + " days", "red")); }
      tr.appendChild(name);
      [s.closes, s.shorts, s.overs].forEach(function (n) { tr.appendChild(td(n, "num")); });
      [s.totalShort, s.totalOver, s.largestShort, s.net].forEach(function (m) { tr.appendChild(td(fmt(m), "num")); });
      cb.appendChild(tr);
    });
    var eb = byId("v-entries"); clear(eb);
    if (!log.entries.length) { var e = el("tr"), ec = td("No differences in this range."); ec.colSpan = 6; e.appendChild(ec); eb.appendChild(e); }
    log.entries.forEach(function (en) {
      var tr = el("tr");
      tr.appendChild(td(en.date)); tr.appendChild(td(en.cashier)); tr.appendChild(td(en.label));
      tr.appendChild(td(fmt(en.amount), "num" + (en.amount.charAt(0) === "-" ? " neg" : "")));
      var n = el("td"); if (en.note) n.textContent = en.note; else if (en.state !== "balanced") n.appendChild(chip("unexplained", "red")); else n.textContent = "within tolerance";
      tr.appendChild(n);
      var s = el("td"); s.appendChild(chip(en.status, stateTone(en.status))); tr.appendChild(s);
      eb.appendChild(tr);
    });
  }

  /* ---------- settings ---------- */

  // "12.5" → 1250 basis points, without floats.
  function toBP(s) {
    var m = /^(\d{1,3})(?:\.(\d{0,2}))?$/.exec(String(s).trim());
    if (!m) return NaN;
    return parseInt(m[1], 10) * 100 + parseInt(((m[2] || "") + "00").slice(0, 2), 10);
  }
  function fromBP(bp) { var f = String(bp % 100); if (f.length < 2) f = "0" + f; return Math.floor(bp / 100) + (bp % 100 ? "." + f.replace(/0$/, "") : ""); }

  var draft = null;

  function drawSettings(fromDefaults) {
    draft = JSON.parse(JSON.stringify(fromDefaults || state.settings));
    byId("s-business").value = fromDefaults ? (state.settings.business || "") : draft.business;
    byId("s-taxId").value = fromDefaults ? (state.settings.taxId || "") : draft.taxId;
    byId("s-address").value = fromDefaults ? (state.settings.address || "") : draft.address;
    byId("s-market").value = draft.market;
    byId("s-cashTolerance").value = draft.cashTolerance;
    byId("s-taxTolerance").value = draft.taxTolerance;
    byId("s-defaultFloat").value = draft.defaultFloat;
    byId("s-gtBasis").value = draft.grandTotalBasis;
    byId("s-denoms").value = draft.denominations.join(", ");
    drawSettingRows();
  }

  function cellInput(obj, key, label, cls) {
    var c = el("td", cls), i = el("input"); i.type = "text"; i.value = obj[key]; i.setAttribute("aria-label", label);
    i.addEventListener("input", function () { obj[key] = i.value; });
    c.appendChild(i); return c;
  }

  function drawSettingRows() {
    var tb = byId("s-tenders"); clear(tb);
    draft.tenders.forEach(function (t, idx) {
      var tr = el("tr");
      tr.appendChild(cellInput(t, "code", "Tender code"));
      tr.appendChild(cellInput(t, "label", "Tender label"));
      var k = el("td"), sel = el("select"); sel.setAttribute("aria-label", "Tender kind");
      ["cash", "digital", "card", "aggregator", "other"].forEach(function (v) { var o = el("option", null, v); o.value = v; sel.appendChild(o); });
      sel.value = t.kind; sel.addEventListener("change", function () { t.kind = sel.value; });
      k.appendChild(sel); tr.appendChild(k);
      var r = el("td"), b = el("button", "btn ghost rowbtn", "Remove"); b.type = "button";
      b.addEventListener("click", function () { draft.tenders.splice(idx, 1); drawSettingRows(); });
      r.appendChild(b); tr.appendChild(r); tb.appendChild(tr);
    });
    var xb = byId("s-taxes"); clear(xb);
    draft.taxClasses.forEach(function (c, idx) {
      var tr = el("tr");
      tr.appendChild(cellInput(c, "code", "Tax class code"));
      tr.appendChild(cellInput(c, "label", "Tax class label"));
      if (c.ratePct === undefined) c.ratePct = fromBP(c.rateBP);
      tr.appendChild(cellInput(c, "ratePct", "Rate percent", "num"));
      var r = el("td"), b = el("button", "btn ghost rowbtn", "Remove"); b.type = "button";
      b.addEventListener("click", function () { draft.taxClasses.splice(idx, 1); drawSettingRows(); });
      r.appendChild(b); tr.appendChild(r); xb.appendChild(tr);
    });
  }

  byId("s-add-tender").addEventListener("click", function () { draft.tenders.push({ code: "", label: "", kind: "digital" }); drawSettingRows(); });
  byId("s-add-tax").addEventListener("click", function () { draft.taxClasses.push({ code: "", label: "", rateBP: 0 }); drawSettingRows(); });
  byId("s-defaults").addEventListener("click", function () {
    api("GET", "/api/defaults?market=" + byId("s-market").value).then(function (d) { drawSettings(d); flash("Defaults loaded. Review, then save.", "ok"); },
      function (e) { flash(e.message, "bad"); });
  });

  byId("s-save").addEventListener("click", function () {
    var bad = null;
    var out = {
      business: byId("s-business").value, taxId: byId("s-taxId").value, address: byId("s-address").value,
      market: byId("s-market").value, cashTolerance: byId("s-cashTolerance").value || "0",
      taxTolerance: byId("s-taxTolerance").value || "0", defaultFloat: byId("s-defaultFloat").value || "0",
      grandTotalBasis: byId("s-gtBasis").value,
      tenders: draft.tenders.map(function (t) { return { code: t.code, label: t.label, kind: t.kind }; }),
      taxClasses: draft.taxClasses.map(function (c) {
        var bp = toBP(c.ratePct === undefined ? fromBP(c.rateBP) : c.ratePct);
        if (isNaN(bp)) bad = "Rate for " + (c.label || c.code || "a tax class") + " must be a percentage like 5 or 12.5.";
        return { code: c.code, label: c.label, rateBP: bp };
      }),
      denominations: byId("s-denoms").value.split(",").map(function (s) { return s.trim(); }).filter(Boolean)
    };
    if (bad) { flash(bad, "bad"); return; }
    api("PUT", "/api/settings", out).then(function (s) {
      state.settings = s.settings; state.currency = s.currency;
      drawSettings(); flash("Settings saved.", "ok");
      if (state.close) loadDay(state.close.date);
    }, function (e) { flash(e.message, "bad"); });
  });

  /* ---------- start ---------- */

  loadState().then(function () {
    byId("day").value = state.today;
    return loadDay(state.today);
  }).catch(function (e) { flash("Could not reach the tool: " + e.message, "bad"); });
})();
