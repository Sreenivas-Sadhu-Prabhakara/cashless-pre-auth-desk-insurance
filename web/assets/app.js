/* Cashless Pre-Auth Desk — the local interface.
 *
 * Every rule lives in the Go package behind /api: the clocks, the
 * reconciliation, the aging and the rupee parser. This file sends what was
 * typed as text and draws the answers; it works out no figure of its own.
 *
 * Everything is built with createElement and textContent, never innerHTML: a
 * patient reference or a note is whatever was typed, and it goes into the page
 * as text. */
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
  function option(value, label) { var o = el("option", null, label); o.value = value; return o; }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); window.scrollTo(0, 0); }

  function api(method, path, body) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error((payload && payload.error) || ("the desk answered " + response.status));
        return payload;
      });
    });
  }

  /* Money arrives as integer paise. Display only: Indian grouping. */
  function rupees(p) {
    var neg = p < 0, v = Math.abs(p);
    var r = String(Math.floor(v / 100)), ps = String(v % 100);
    if (ps.length < 2) ps = "0" + ps;
    if (r.length > 3) {
      var head = r.slice(0, -3), tail = r.slice(-3), groups = [];
      while (head.length > 2) { groups.unshift(head.slice(-2)); head = head.slice(0, -2); }
      groups.unshift(head);
      r = groups.join(",") + "," + tail;
    }
    return (neg ? "-₹" : "₹") + r + "." + ps;
  }
  /* What goes back into an input: no grouping, read again by the same server parser. */
  function plain(p) { var v = Math.abs(p || 0), ps = String(v % 100); return Math.floor(v / 100) + "." + (ps.length < 2 ? "0" + ps : ps); }
  function moment(iso) {
    if (!iso) return "";
    var d = new Date(iso);
    var ist = new Date(d.getTime() + (330 + d.getTimezoneOffset()) * 60000);
    function two(n) { return n < 10 ? "0" + n : String(n); }
    return ist.getFullYear() + "-" + two(ist.getMonth() + 1) + "-" + two(ist.getDate()) + " " + two(ist.getHours()) + ":" + two(ist.getMinutes());
  }
  function localInput(iso) { return moment(iso).replace(" ", "T"); }

  var state = null, current = null, correcting = null, deskTimer = null;

  /* ---------- tabs ---------- */
  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));
  function show(name) {
    tabs.forEach(function (b) {
      var on = b.getAttribute("data-tab") === name;
      b.setAttribute("aria-pressed", on ? "true" : "false");
      byId("panel-" + b.getAttribute("data-tab")).hidden = !on;
    });
    flash("");
    if (deskTimer) { clearInterval(deskTimer); deskTimer = null; }
    if (name === "desk") { loadDesk(); deskTimer = setInterval(loadDesk, 30000); }
    if (name === "aging") loadAging();
    if (name === "case" && current) loadCase(current.id);
  }
  tabs.forEach(function (b) { b.addEventListener("click", function () { show(b.getAttribute("data-tab")); }); });

  /* ---------- state ---------- */
  function loadState() {
    return api("GET", "api/state").then(function (s) {
      state = s;
      byId("data-file").textContent = s.dataFile;
      byId("data-file-full").textContent = s.dataFile;
      fillPackages(byId("n-package"));
      fillPackages(byId("o-package"));
      fillCases();
      fillNames();
      fillSettings();
      var cat = byId("e-category"); clear(cat);
      s.categories.forEach(function (c) { cat.appendChild(option(c, c)); });
      var st = s.settings, warn = [];
      if (!st.preauthConfirmed) warn.push("the " + st.preauthMinutes + "-minute pre-authorisation limit");
      if (!st.dischargeConfirmed) warn.push("the " + st.dischargeMinutes + "-minute discharge limit");
      var banner = byId("unconfirmed");
      banner.textContent = warn.length ? "Not yet confirmed by you: " + warn.join(" and ") + ". Clocks using it are marked, and case files print as drafts. Confirm under Settings." : "";
      banner.hidden = !warn.length;
      var snap = [];
      snap.push(st.hospital ? "Hospital: " + st.hospital : "Hospital name not set");
      snap.push(st.rohini ? "ROHINI ID: " + st.rohini : "ROHINI ID not set: set it under Settings before opening cases");
      byId("n-snapshot").textContent = snap.join(" · ") + ". These, the document lists and the package rate are copied into the case when it is opened.";
    });
  }

  function fillPackages(select) {
    clear(select);
    select.appendChild(option("", "No package: itemised billing"));
    state.settings.packages.forEach(function (p) {
      var id = key(p.network) + "|" + key(p.code);
      select.appendChild(option(id, p.network + " · " + p.code + " · " + p.name + " · " + rupees(p.ratePaise)));
    });
  }
  function key(s) { return String(s || "").toLowerCase().replace(/[^a-z0-9]+/g, ""); }

  function fillNames() {
    var ins = {}, tpa = {};
    state.cases.forEach(function (c) { if (c.insurer) ins[c.insurer] = 1; if (c.tpa) tpa[c.tpa] = 1; });
    [["insurer-names", ins], ["tpa-names", tpa]].forEach(function (pair) {
      var dl = byId(pair[0]); clear(dl);
      Object.keys(pair[1]).sort().forEach(function (n) { dl.appendChild(option(n, n)); });
    });
  }

  function fillCases() {
    var pick = byId("c-pick"), filter = key(byId("c-filter").value), was = pick.value;
    clear(pick);
    var shown = state.cases.filter(function (c) {
      return !filter || key(c.id + c.patient + c.insurer + c.tpa).indexOf(filter) >= 0;
    }).slice().reverse();
    if (!shown.length) pick.appendChild(option("", state.cases.length ? "No case matches" : "No case yet"));
    shown.forEach(function (c) {
      pick.appendChild(option(c.id, c.id + " · " + c.patient + " · " + c.insurer + (c.tpa ? " / " + c.tpa : "") + " · " + c.status));
    });
    if (was && shown.some(function (c) { return c.id === was; })) pick.value = was;
    byId("c-empty").hidden = state.cases.length > 0;
  }
  byId("c-filter").addEventListener("input", fillCases);
  byId("c-pick").addEventListener("change", function () { if (byId("c-pick").value) loadCase(byId("c-pick").value); });

  /* ---------- desk ---------- */
  function loadDesk() {
    api("GET", "api/desk").then(function (d) {
      byId("desk-now").textContent = "Desk clock: " + d.now + ".";
      var list = byId("desk-list"); clear(list);
      d.items.forEach(function (it) {
        var li = el("li", "desk-item " + it.state);
        var head = el("p", "head");
        head.appendChild(el("span", "chip " + it.state, it.state.replace("-", " ")));
        var link = el("button", "linkish", it.case + " · " + it.patient);
        link.type = "button";
        link.addEventListener("click", function () { openCase(it.case); });
        head.appendChild(link);
        head.appendChild(el("span", "payer", it.payer));
        li.appendChild(head);
        li.appendChild(el("p", "text", it.text));
        list.appendChild(li);
      });
      var empty = byId("desk-empty");
      empty.hidden = d.items.length > 0;
      empty.textContent = state && state.cases.length
        ? "Nothing waiting among the cases recorded here. A request, query or bill that was never recorded cannot appear."
        : "No case yet. Open one under New case.";
    }).catch(fail);
  }

  /* ---------- new case ---------- */
  byId("new-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("POST", "api/entry", { kind: "open", header: {
      patient: byId("n-patient").value, insurer: byId("n-insurer").value, tpa: byId("n-tpa").value,
      policy: byId("n-policy").value, claimNo: byId("n-claim").value, admit: byId("n-admit").value,
      packageId: byId("n-package").value } }).then(function (e) {
      byId("new-form").reset();
      return loadState().then(function () { openCase(e.case); flash("Case " + e.case + " opened.", "ok"); });
    }).catch(fail);
  });

  function openCase(id) {
    show("case");
    byId("c-filter").value = "";
    fillCases();
    byId("c-pick").value = id;
    loadCase(id);
  }

  /* ---------- case file ---------- */
  function loadCase(id) {
    return api("GET", "api/case?id=" + encodeURIComponent(id)).then(function (c) {
      current = c;
      drawCase(c);
    }).catch(fail);
  }

  function dl(host, pairs) {
    var list = el("dl", "facts");
    pairs.forEach(function (p) {
      var d = el("div", p[2] || "");
      d.appendChild(el("dt", null, p[0]));
      d.appendChild(el("dd", null, p[1]));
      list.appendChild(d);
    });
    host.appendChild(list);
  }

  function drawCase(c) {
    byId("c-body").hidden = false;
    var h = c.header, head = byId("c-head"); clear(head);
    var st = el("p", "status " + (c.statusOk ? "ok" : "open"), c.id + " · " + c.status);
    head.appendChild(st);
    dl(head, [
      ["Patient reference", h.patient], ["Admitted", h.admit],
      ["Insurer", h.insurer], ["TPA", h.tpa || "none: insurer direct"],
      ["Policy or card", h.policy || "not given"], ["Claim number", h.claimNo || "not given"],
      ["Package", h.packageCode ? h.packageNetwork + " · " + h.packageCode + " · " + h.packageName + " · " + rupees(h.packageRatePaise) : "none: itemised billing"],
      ["Hospital", h.hospital || "not set when opened", h.hospital ? "" : "missing"],
      ["ROHINI ID", h.rohini || "not set when this case was opened", h.rohini ? "" : "missing"]
    ]);

    var draft = c.timers.some(function (t) { return t.limitMinutes > 0 && !t.limitConfirmed; });
    byId("c-draft").hidden = !draft;

    drawRecon(c.recon);

    var timers = byId("c-timers"); clear(timers);
    if (!c.timers.length) timers.appendChild(el("li", "empty", "No authorisation request recorded."));
    c.timers.forEach(function (t) {
      var li = el("li", "timer " + t.state);
      var p = el("p", "head");
      p.appendChild(el("span", "chip " + t.state, t.state));
      p.appendChild(el("strong", null, t.stage + " request, entry " + t.requestSeq));
      p.appendChild(el("span", "when", "requested " + moment(t.requestedAt) + (t.decidedAt ? " · answered " + moment(t.decidedAt) : "")));
      li.appendChild(p);
      li.appendChild(el("p", "text", t.text));
      timers.appendChild(li);
    });

    var issues = byId("c-issues"); clear(issues);
    if (!c.issues.length) issues.appendChild(el("li", "empty", "No query, deduction or denial recorded."));
    c.issues.forEach(function (is) {
      var li = el("li", "issue " + is.state);
      var p = el("p", "head");
      p.appendChild(el("span", "chip " + is.state, is.state.replace("-", " ")));
      p.appendChild(el("strong", null, is.kind + ", entry " + is.seq + (is.amountPaise ? " · " + rupees(is.amountPaise) : "")));
      p.appendChild(el("span", "when", "raised " + moment(is.raisedAt)));
      li.appendChild(p);
      li.appendChild(el("p", "text", is.text));
      var due;
      if (is.repliedAt) due = "Answered " + moment(is.repliedAt) + " (entry " + is.replySeq + ")" + (is.due ? ", reply was due by " + is.due.slice(0, 10) : "") + ".";
      else if (!is.due) due = "No reply deadline: the days to answer were not set when this was recorded. Not on time and not late; unknown.";
      else due = "Reply due by " + is.due.slice(0, 10) + (is.daysLeft < 0 ? ": " + (-is.daysLeft) + " days late." : ": " + is.daysLeft + " days left.");
      li.appendChild(el("p", "due", due));
      if (!is.repliedAt) {
        var b = el("button", "small", "Record the reply");
        b.type = "button";
        b.addEventListener("click", function () { startEntry("reply", is.seq); });
        li.appendChild(b);
      }
      issues.appendChild(li);
    });

    drawDocs(byId("c-docs-pre"), c.preauthDocs, "preauth");
    drawDocs(byId("c-docs-final"), c.finalDocs, "final");

    var target = byId("e-target"); clear(target);
    c.issues.forEach(function (is) {
      target.appendChild(option(String(is.seq), "entry " + is.seq + ": " + is.kind + " · " + is.text));
    });
    if (!c.issues.length) target.appendChild(option("", "nothing to answer"));

    drawTimeline(c);
    if (!correcting) resetEntry();
  }

  function drawRecon(r) {
    var body = byId("c-recon").tBodies[0]; clear(body);
    function row(label, amount, cls, sign) {
      var tr = el("tr", cls || "");
      tr.appendChild(el("td", null, label));
      tr.appendChild(el("td", "num", amount === null ? "not recorded" : (sign || "") + rupees(amount)));
      body.appendChild(tr);
    }
    row("Final bill", r.hasBill ? r.billedPaise : null);
    r.byCategory.forEach(function (s) { row("less: " + s.name, s.amountPaise, "sub", "− "); });
    if (r.basis === "approved") {
      row("less: cut with no reason recorded", r.unexplainedPaise, r.unexplainedPaise !== 0 ? "alarm" : "sub", "− ");
      row("Approved by the insurer", r.approvedPaise, "total");
    } else {
      row("Approved by the insurer", null, "total");
    }
    row("less: received", r.receivedPaise, "sub", "− ");
    row("less: TDS withheld", r.tdsPaise, "sub", "− ");
    if (r.basis) row(r.basis === "approved" ? "Outstanding against the approval" : "Outstanding against the bill (no approval yet)", r.outstandingPaise, "total" + (r.outstandingPaise < 0 ? " alarm" : ""));
    if (r.packageRatePaise) row("Package rate the case was opened at", r.packageRatePaise, "sub");
    var warn = byId("c-warn"); clear(warn);
    r.warnings.forEach(function (w) { warn.appendChild(el("li", null, w)); });
  }

  function drawDocs(host, set, name) {
    clear(host);
    if (set.noList) { host.appendChild(el("li", "missing", "This case was opened with an empty list, so nothing can be checked. Nothing here means complete.")); return; }
    set.items.forEach(function (d) {
      var li = el("li", d.present ? "done" : "");
      var label = el("label");
      var box = el("input"); box.type = "checkbox"; box.checked = d.present;
      box.addEventListener("change", function () {
        api("POST", "api/entry", { case: current.id, kind: "doc", set: name, item: d.item, present: box.checked })
          .then(function () { loadCase(current.id); }).catch(function (e) { box.checked = !box.checked; fail(e); });
      });
      label.appendChild(box);
      label.appendChild(el("span", null, d.item));
      li.appendChild(label);
      host.appendChild(li);
    });
    host.appendChild(el("li", "count", set.missing ? set.missing + " of " + set.items.length + " not yet marked present" : "All " + set.items.length + " on this case's list marked present"));
  }

  var kindNames = { open: "Case details", request: "Requested", decision: "Answered", bill: "Final bill", submit: "Submitted",
    deduction: "Deduction", reply: "Replied", payment: "Payment", doc: "Document", "void": "Struck out" };

  function describe(e) {
    var bits = [];
    switch (e.kind) {
      case "open": bits.push(e.header.patient, e.header.insurer + (e.header.tpa ? " / " + e.header.tpa : ""), e.header.packageCode ? "package " + e.header.packageCode + " at " + rupees(e.header.packageRatePaise) : "no package"); break;
      case "request": bits.push(e.stage, e.amountPaise ? rupees(e.amountPaise) + " asked" : "", e.limitMinutes ? "limit " + e.limitMinutes + " min" + (e.limitConfirmed ? "" : " (unconfirmed)") : "no limit held"); break;
      case "decision": bits.push(e.stage, e.outcome, e.outcome === "approved" ? rupees(e.amountPaise || 0) : ""); break;
      case "bill": bits.push(rupees(e.amountPaise)); break;
      case "deduction": bits.push(rupees(e.amountPaise), e.category); break;
      case "reply": bits.push("to entry " + e.target); break;
      case "payment": bits.push(rupees(e.amountPaise || 0) + " received", e.tdsPaise ? rupees(e.tdsPaise) + " TDS" : ""); break;
      case "doc": bits.push(e.set === "preauth" ? "pre-auth set" : "final set", e.item, e.present ? "present" : "not present"); break;
      case "void": bits.push("strikes out entry " + e.supersedes); break;
    }
    if (e.ref) bits.push("ref " + e.ref);
    if (e.note) bits.push(e.note);
    if (e.supersedes && e.kind !== "void") bits.push("replaces entry " + e.supersedes);
    if (e.reason) bits.push("because: " + e.reason);
    return bits.filter(Boolean).join(" · ");
  }

  function drawTimeline(c) {
    var body = byId("c-timeline").tBodies[0]; clear(body);
    var labels = ["#", "What", "Happened", "Recorded", "Details", ""];
    c.timeline.slice().reverse().forEach(function (e) {
      var tr = el("tr", e.supersededBy ? "struck" : "");
      var cells = [String(e.seq), kindNames[e.kind] || e.kind, moment(e.occurredAt), moment(e.recordedAt),
        describe(e) + (e.supersededBy ? " · replaced by entry " + e.supersededBy : "")];
      cells.forEach(function (text, i) { var td = el("td", i === 4 ? "details" : "", text); td.setAttribute("data-label", labels[i]); tr.appendChild(td); });
      var acts = el("td", "acts"); acts.setAttribute("data-label", "");
      if (!e.supersededBy && e.kind !== "void" && e.kind !== "doc") {
        var fix = el("button", "small", "Correct"); fix.type = "button";
        fix.addEventListener("click", function () { startCorrection(e); });
        acts.appendChild(fix);
        if (e.kind !== "open") {
          var strike = el("button", "small danger", "Strike out"); strike.type = "button";
          strike.addEventListener("click", function () { startVoid(e); });
          acts.appendChild(strike);
        }
      }
      tr.appendChild(acts);
      body.appendChild(tr);
    });
  }

  /* ---------- the entry form ---------- */
  var kindSel = byId("e-kind");
  function toggleFields() {
    var kind = kindSel.value, outcome = byId("e-outcome").value;
    Array.prototype.forEach.call(document.querySelectorAll("#entry-form [data-for]"), function (node) {
      var list = node.getAttribute("data-for").split(" ");
      node.hidden = !(list.indexOf(kind) >= 0 || (list.indexOf("correction") >= 0 && correcting));
    });
    var labels = { request: "Amount requested (optional)", decision: "Amount approved", bill: "Final bill amount", deduction: "Amount deducted", payment: "Amount received" };
    byId("e-amount-label").textContent = labels[kind] || "Amount";
    var amountField = byId("e-amount").closest(".field");
    if (kind === "decision") amountField.hidden = outcome !== "approved";
    var notes = { decision: outcome === "query" ? "What the query asks for" : outcome === "denied" ? "Reason given for the denial" : "Note (optional)",
      reply: "What was sent in reply", deduction: "Detail from the settlement letter (optional)" };
    byId("e-note-label").textContent = notes[kind] || "Note (optional)";
    if (kind === "request") {
      var stage = byId("e-stage");
      if (stage.value === "claim") stage.value = "initial";
    }
  }
  kindSel.addEventListener("change", toggleFields);
  byId("e-outcome").addEventListener("change", toggleFields);

  function resetEntry() {
    correcting = null;
    kindSel.disabled = false;
    byId("entry-form").reset();
    byId("e-correcting").hidden = true;
    byId("e-cancel").hidden = true;
    byId("e-save").textContent = "Record it";
    var openOpt = kindSel.querySelector("option[value=open]"), voidOpt = kindSel.querySelector("option[value=void]");
    openOpt.hidden = true; voidOpt.hidden = true;
    if (kindSel.value === "open" || kindSel.value === "void") kindSel.value = "request";
    toggleFields();
  }
  byId("e-cancel").addEventListener("click", resetEntry);

  function startEntry(kind, target) {
    resetEntry();
    kindSel.value = kind;
    if (target) byId("e-target").value = String(target);
    toggleFields();
    byId("e-title").scrollIntoView();
  }

  function correctionBanner(text) {
    var p = byId("e-correcting");
    p.textContent = text;
    p.hidden = false;
    byId("e-cancel").hidden = false;
    kindSel.disabled = true;
    toggleFields();
    byId("e-title").scrollIntoView();
  }

  function startCorrection(e) {
    resetEntry();
    correcting = e;
    var opt = kindSel.querySelector("option[value=" + e.kind + "]"); opt.hidden = false;
    kindSel.value = e.kind;
    byId("e-when").value = localInput(e.occurredAt);
    if (e.stage) byId("e-stage").value = e.stage;
    if (e.outcome) byId("e-outcome").value = e.outcome;
    byId("e-amount").value = e.amountPaise ? plain(e.amountPaise) : "";
    byId("e-tds").value = e.tdsPaise ? plain(e.tdsPaise) : "";
    if (e.category) byId("e-category").value = e.category;
    byId("e-ref").value = e.ref || "";
    byId("e-note").value = e.note || "";
    if (e.kind === "reply") byId("e-target").value = String(e.target);
    if (e.kind === "open") {
      var h = e.header;
      byId("o-patient").value = h.patient; byId("o-admit").value = h.admit; byId("o-insurer").value = h.insurer;
      byId("o-tpa").value = h.tpa; byId("o-policy").value = h.policy; byId("o-claim").value = h.claimNo;
      var pk = byId("o-package");
      if (h.packageId && !Array.prototype.some.call(pk.options, function (o) { return o.value === h.packageId; })) {
        pk.appendChild(option(h.packageId, h.packageCode + " (no longer in Settings, kept at " + rupees(h.packageRatePaise) + ")"));
      }
      pk.value = h.packageId || "";
    }
    byId("e-save").textContent = "Record the correction";
    correctionBanner("Correcting entry " + e.seq + ". The original stays in the timeline, marked as replaced.");
  }

  function startVoid(e) {
    resetEntry();
    correcting = e;
    var opt = kindSel.querySelector("option[value=void]"); opt.hidden = false;
    kindSel.value = "void";
    byId("e-save").textContent = "Strike it out";
    correctionBanner("Striking out entry " + e.seq + " (" + describe(e) + "). It stays in the timeline, marked as struck out, and no longer counts.");
  }

  byId("entry-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    if (!current) return;
    var kind = kindSel.value;
    var body = { case: current.id, kind: kind, occurredAt: byId("e-when").value, note: byId("e-note").value,
      stage: byId("e-stage").value, outcome: byId("e-outcome").value, amount: byId("e-amount").value, tds: byId("e-tds").value,
      ref: byId("e-ref").value, category: byId("e-category").value, target: Number(byId("e-target").value) || 0 };
    if (kind === "request" || kind === "bill" || kind === "submit" || kind === "deduction" || kind === "reply" || kind === "payment") delete body.outcome;
    if (kind !== "request" && kind !== "decision") delete body.stage;
    if (kind === "decision" && body.outcome !== "approved") body.amount = "";
    if (kind === "open") {
      body.header = { patient: byId("o-patient").value, admit: byId("o-admit").value, insurer: byId("o-insurer").value, tpa: byId("o-tpa").value,
        policy: byId("o-policy").value, claimNo: byId("o-claim").value, packageId: byId("o-package").value, refreshPackage: byId("o-refresh").checked };
    }
    if (correcting) { body.supersedes = correcting.seq; body.reason = byId("e-reason").value; }
    api("POST", "api/entry", body).then(function (saved) {
      correcting = null;
      flash("Entry " + saved.seq + " recorded at " + moment(saved.recordedAt) + " IST.", "ok");
      return loadState().then(function () { return loadCase(current.id); });
    }).catch(fail);
  });

  byId("c-print").addEventListener("click", function () { window.print(); });

  /* ---------- receivables ---------- */
  function agingQuery() {
    var q = "?by=" + encodeURIComponent(byId("a-by").value);
    if (byId("a-asof").value) q += "&asOf=" + encodeURIComponent(byId("a-asof").value);
    return q;
  }
  byId("a-run").addEventListener("click", loadAging);
  byId("a-by").addEventListener("change", loadAging);
  byId("a-asof").addEventListener("change", loadAging);

  function count(host, n, label, cls) {
    var c = el("div", "c " + (cls || ""));
    c.appendChild(el("div", "n", n));
    c.appendChild(el("div", "l", label));
    host.appendChild(c);
  }

  function table(headers, rows, cls) {
    var wrap = el("div", "tablewrap"); wrap.tabIndex = 0;
    var t = el("table", "breakdown stack " + (cls || ""));
    var tr = el("tr");
    headers.forEach(function (h, i) { tr.appendChild(el("th", h[1] ? "num" : "", h[0])); });
    var thead = el("thead"); thead.appendChild(tr); t.appendChild(thead);
    var tb = el("tbody");
    rows.forEach(function (r) {
      var row = el("tr", r.cls || "");
      r.cells.forEach(function (text, i) {
        var td = el("td", headers[i][1] ? "num" : "", text);
        td.setAttribute("data-label", headers[i][0]);
        row.appendChild(td);
      });
      if (r.onclick) { row.classList.add("clickable"); row.tabIndex = 0; row.addEventListener("click", r.onclick); row.addEventListener("keydown", function (ev) { if (ev.key === "Enter") r.onclick(); }); }
      tb.appendChild(row);
    });
    t.appendChild(tb);
    wrap.appendChild(t);
    return wrap;
  }

  function loadAging() {
    byId("a-csv").href = "api/aging.csv" + agingQuery();
    api("GET", "api/aging" + agingQuery()).then(function (a) {
      var counts = byId("a-counts"); clear(counts);
      count(counts, rupees(a.totalPaise), "owed or awaiting approval", "amber");
      var denied = 0, unexplained = 0;
      a.groups.forEach(function (g) { denied += g.deniedPaise; unexplained += g.unexplainedPaise; });
      var unsub = 0; a.unsubmitted.forEach(function (r) { unsub += r.outstandingPaise; });
      count(counts, rupees(unsub), a.unsubmitted.length + " billed, not submitted", a.unsubmitted.length ? "red" : "");
      count(counts, rupees(denied), "denied, not counted", denied ? "red" : "");
      count(counts, rupees(unexplained), "cut with no reason", unexplained ? "red" : "");
      count(counts, String(a.settled), "settled, not shown", "green");

      var body = byId("a-body"); clear(body);
      body.appendChild(el("p", "hint", "As of " + a.asOf + ", grouped by " + a.by + "."));
      if (!a.groups.length && !a.unsubmitted.length) {
        body.appendChild(el("p", "empty", state && state.cases.length
          ? "No submitted claim is waiting on payment among the cases recorded here." + (a.unbilled.length ? " " + a.unbilled.length + " case(s) have no final bill yet." : "")
          : "No case yet."));
      }
      a.groups.forEach(function (g) {
        var box = el("div", "group");
        var h = el("h3", null, g.name);
        box.appendChild(h);
        var sums = [];
        sums.push(rupees(g.outstandingPaise) + " approved and unpaid");
        if (g.pendingPaise) sums.push(rupees(g.pendingPaise) + " billed, awaiting approval");
        if (g.deniedPaise) sums.push(rupees(g.deniedPaise) + " denied");
        if (g.unexplainedPaise) sums.push(rupees(g.unexplainedPaise) + " cut with no reason");
        box.appendChild(el("p", "sums", sums.join(" · ")));
        if (g.spellings.length) box.appendChild(el("p", "lookalike", "Typed " + g.spellings.length + " ways, counted as one: " + g.spellings.join(" · ")));
        if (g.lookAlikes.length) box.appendChild(el("p", "lookalike", "Kept apart, but may be the same payer: " + g.lookAlikes.join(" · ") + ". If so, correct the case details so they match."));
        box.appendChild(table(a.buckets.map(function (b) { return [b + " days", true]; }),
          [{ cells: g.byBucketPaise.map(rupees) }], "buckets"));
        box.appendChild(table([["Case"], ["Patient"], ["Status"], ["Submitted"], ["Days", true], ["Billed", true], ["Approved", true], ["Received + TDS", true], ["Outstanding", true]],
          g.rows.map(function (r) {
            return { cls: r.unexplainedPaise || r.openIssues ? "flag" : "", onclick: function () { openCase(r.case); },
              cells: [r.case, r.patient, r.status + (r.openIssues ? " · " + r.openIssues + " unanswered" : ""), r.submitted, String(r.days),
                rupees(r.billedPaise), r.basis === "approved" ? rupees(r.approvedPaise) : "none yet", rupees(r.receivedPaise + r.tdsPaise),
                rupees(r.outstandingPaise) + (r.basis === "billed" ? " (vs bill)" : "")] };
          })));
        body.appendChild(box);
      });
      if (a.unsubmitted.length) {
        var u = el("div", "group alarm");
        u.appendChild(el("h3", null, "Billed but the claim file is not submitted"));
        u.appendChild(el("p", "sums", "No insurer is chasing these, and none of them is aging: the clock has not started."));
        u.appendChild(table([["Case"], ["Patient"], ["Payer"], ["Billed", true]], a.unsubmitted.map(function (r) {
          return { onclick: function () { openCase(r.case); }, cells: [r.case, r.patient, r.payer, rupees(r.billedPaise)] };
        })));
        body.appendChild(u);
      }
      if (a.unbilled.length) body.appendChild(el("p", "hint", "No final bill recorded yet, so not on this view: " + a.unbilled.join(", ") + "."));
    }).catch(fail);
  }

  /* ---------- settings ---------- */
  function fillSettings() {
    var s = state.settings;
    byId("s-hospital").value = s.hospital; byId("s-rohini").value = s.rohini;
    byId("s-preauth").value = s.preauthMinutes; byId("s-preauth-ok").checked = s.preauthConfirmed;
    byId("s-discharge").value = s.dischargeMinutes; byId("s-discharge-ok").checked = s.dischargeConfirmed;
    byId("s-reply").value = s.replyDays;
    byId("s-docs-pre").value = (s.preauthDocs || []).join("\n");
    byId("s-docs-final").value = (s.finalDocs || []).join("\n");
    byId("s-packages").value = s.packages.map(function (p) {
      return [p.network, p.code, p.name, plain(p.ratePaise), p.effective].join(" | ");
    }).join("\n");
  }
  function lines(id) { return byId(id).value.split("\n").map(function (l) { return l.trim(); }).filter(Boolean); }

  byId("s-save").addEventListener("click", function () {
    var packages = [], bad = null;
    lines("s-packages").forEach(function (l, i) {
      var f = l.split("|").map(function (x) { return x.trim(); });
      if (f.length < 4 || f.length > 5) bad = "Package line " + (i + 1) + " needs network | code | name | rate | effective date: " + l;
      packages.push({ network: f[0] || "", code: f[1] || "", name: f[2] || "", rate: f[3] || "", effective: f[4] || "" });
    });
    if (bad) { fail(new Error(bad)); return; }
    api("PUT", "api/settings", {
      hospital: byId("s-hospital").value, rohini: byId("s-rohini").value,
      preauthMinutes: Number(byId("s-preauth").value), preauthConfirmed: byId("s-preauth-ok").checked,
      dischargeMinutes: Number(byId("s-discharge").value), dischargeConfirmed: byId("s-discharge-ok").checked,
      replyDays: Number(byId("s-reply").value), preauthDocs: lines("s-docs-pre"), finalDocs: lines("s-docs-final"), packages: packages
    }).then(function (res) {
      var notes = byId("s-notes"); clear(notes);
      res.notes.forEach(function (n) { notes.appendChild(el("li", null, n)); });
      flash("Settings saved." + (res.notes.length ? " Read the notes below the Save button." : ""), "ok");
      return loadState();
    }).catch(fail);
  });

  loadState().then(function () { show("desk"); }).catch(fail);
})();
