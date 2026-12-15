/* Service-Van Parts Inventory — the local interface.
 *
 * Every rule lives in the Go package behind /api. This file reads the answers
 * and draws them; it works nothing out for itself, so there is no second copy
 * of the replay, the reorder arithmetic or the order suggestion to drift out of
 * step with the one that is tested.
 *
 * Everything is built with createElement and textContent rather than innerHTML:
 * a part name or a job reference is whatever somebody typed, and it goes into
 * the page as text and never as markup.
 *
 * Every <option> is given an explicit value, including the placeholders. An
 * option with no value submits its own label, which is how "— pick one —" ends
 * up in a register as a part code. The server re-checks every selection
 * anyway. */
(function () {
  "use strict";

  /* ---------- small helpers ---------- */

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }

  function clear(node) {
    while (node.firstChild) node.removeChild(node.firstChild);
  }

  function byId(id) { return document.getElementById(id); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message;
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }

  function query(params) {
    var parts = [];
    Object.keys(params).forEach(function (key) {
      var value = params[key];
      if (value === undefined || value === null || value === "") return;
      parts.push(encodeURIComponent(key) + "=" + encodeURIComponent(value));
    });
    return parts.length ? "?" + parts.join("&") : "";
  }

  function api(method, path, body) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      var type = response.headers.get("Content-Type") || "";
      if (type.indexOf("application/json") < 0) {
        if (!response.ok) throw new Error("the tool returned " + response.status);
        return response.text();
      }
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error((payload && payload.error) || ("the tool returned " + response.status));
        return payload;
      });
    });
  }

  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  // money formats minor units without dividing in floating point: the integer
  // is split, so 215.50 is 215.50 and not 215.49999999999997.
  function money(minor) {
    if (minor === undefined || minor === null) minor = 0;
    var sign = minor < 0 ? "-" : "";
    var v = Math.abs(Math.round(minor));
    var major = Math.floor(v / 100);
    var rest = v - major * 100;
    var symbol = state && state.symbol ? state.symbol : "";
    return sign + symbol + String(major) + "." + (rest < 10 ? "0" : "") + String(rest);
  }

  function fillSelect(select, options, keepValue) {
    var previous = keepValue ? select.value : null;
    clear(select);
    options.forEach(function (pair) {
      var option = document.createElement("option");
      option.value = pair[0];            // always explicit, placeholders included
      option.textContent = pair[1];
      select.appendChild(option);
    });
    if (previous !== null) {
      for (var i = 0; i < select.options.length; i++) {
        if (select.options[i].value === previous) { select.value = previous; return; }
      }
    }
  }

  function chipFor(stateName) {
    var map = {
      "below": ["red", "below level"],
      "ok": ["green", "above level"],
      "no-level-set": ["grey", "no level set"],
      "unreconciled": ["amber", "unreconciled"]
    };
    var pair = map[stateName] || ["grey", stateName];
    return el("span", "chip " + pair[0], pair[1]);
  }

  function count(box, cls, n, label) {
    var card = el("div", "c " + cls);
    card.appendChild(el("div", "n", n));
    card.appendChild(el("div", "l", label));
    box.appendChild(card);
  }

  /* ---------- state the page keeps ---------- */

  var state = null;       // the last /api/state payload
  var draftLines = [];    // the order being put together

  function currentVan() {
    var select = byId("van");
    return select && select.value ? select.value : "";
  }

  function who() { return byId("who").value.trim(); }

  function partOptions(placeholder) {
    var options = [["", placeholder || "— pick a part —"]];
    (state ? state.parts : []).forEach(function (part) {
      options.push([part.code, part.code + " · " + part.name + (part.retired ? " (retired)" : "")]);
    });
    return options;
  }

  function locationOptions(placeholder, kind) {
    var options = placeholder === null ? [] : [["", placeholder || "— pick a van or store —"]];
    (state ? state.locations : []).forEach(function (loc) {
      if (kind && loc.kind !== kind) return;
      options.push([loc.id, loc.name + " · " + (loc.kind === "warehouse" ? "store" : "van") + (loc.retired ? " (retired)" : "")]);
    });
    return options;
  }

  /* ---------- tabs ---------- */

  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));

  function show(name) {
    tabs.forEach(function (button) {
      var on = button.getAttribute("data-tab") === name;
      button.setAttribute("aria-pressed", on ? "true" : "false");
      var panel = byId("panel-" + button.getAttribute("data-tab"));
      if (panel) panel.hidden = !on;
    });
    flash("");
    if (name === "board") loadBoard().catch(fail);
    if (name === "register") loadRegister().catch(fail);
    if (name === "levels") drawLevels();
    if (name === "orders") loadOrders().catch(fail);
    if (name === "jobs") loadJobs().catch(fail);
    if (name === "reconcile") loadReconciliation().catch(fail);
    if (name === "scan") byId("scan-code").focus();
  }

  tabs.forEach(function (button) {
    button.addEventListener("click", function () { show(button.getAttribute("data-tab")); });
  });

  /* ---------- van board ---------- */

  function loadBoard() {
    var van = currentVan();
    byId("board-csv").setAttribute("href", "api/stock.csv" + query({ location: van }));
    return api("GET", "api/board" + query({ location: van })).then(function (payload) {
      var counts = byId("board-counts");
      clear(counts);
      count(counts, "red", payload.summary.below, "below level");
      count(counts, "green", payload.summary.ok, "above level");
      count(counts, "grey", payload.summary.noLevel, "no level set");
      count(counts, "amber", payload.summary.unreconciled, "unreconciled");

      var body = byId("board-table").tBodies[0];
      clear(body);
      payload.rows.forEach(function (row) {
        var tr = el("tr", row.state === "unreconciled" ? "bad" : null);
        var part = el("td");
        part.appendChild(el("strong", null, row.part));
        part.appendChild(el("span", "sub2", row.partName + (row.unit ? " · " + row.unit : "")));
        if (!van) part.appendChild(el("span", "sub2", row.locationName));
        tr.appendChild(part);

        var qty = el("td", "num");
        qty.textContent = row.unreconciled ? "—" : String(row.qty);
        if (row.unreconciled) qty.appendChild(el("span", "sub2", "withheld"));
        tr.appendChild(qty);

        tr.appendChild(el("td", "num", row.hasLevel ? String(row.level) + (row.topUpTo ? " → " + row.topUpTo : "") : "—"));

        var st = el("td");
        st.appendChild(chipFor(row.state));
        tr.appendChild(st);

        tr.appendChild(el("td", "num", row.onOrder ? String(row.onOrder) : "—"));
        tr.appendChild(el("td", "num", row.suggested ? String(row.suggested) : "—"));
        tr.appendChild(el("td", "basis", row.basis.note || row.stateNote));
        body.appendChild(tr);
      });

      var empty = byId("board-empty");
      empty.hidden = payload.rows.length > 0;
      if (!payload.rows.length) {
        empty.textContent = van
          ? "Nothing has been recorded for this van and no reorder level is set on it. That is not an empty van — it is a van this tool knows nothing about."
          : "Nothing has been recorded yet. Add your parts and vans under “Parts, vans & data”, then record what is on each van as a receipt into the store and an issue onto the van.";
      }
      return payload;
    });
  }

  /* ---------- scan ---------- */

  function runScan() {
    var code = byId("scan-code").value.trim();
    var out = byId("scan-result");
    clear(out);
    if (!code) { flash("Scan or type a part code.", "bad"); return; }
    api("GET", "api/scan" + query({ code: code, location: currentVan() })).then(function (payload) {
      var box = el("div", "scanbox " + (payload.found ? "hit" : "miss"));
      box.appendChild(el("div", "k", payload.found ? "Found" : "Not in this register"));
      box.appendChild(el("div", "v", payload.found ? payload.part.code + " · " + payload.part.name : payload.code));
      box.appendChild(el("div", "sub", payload.note));
      out.appendChild(box);
      if (!payload.found || !payload.rows.length) return;

      var table = el("table", "board");
      var head = el("thead");
      var hr = el("tr");
      ["Where", "On hand", "Reorder at", "State", "On order"].forEach(function (h, i) {
        hr.appendChild(el("th", i > 0 ? "num" : null, h));
      });
      head.appendChild(hr);
      table.appendChild(head);
      var body = el("tbody");
      payload.rows.forEach(function (row) {
        var tr = el("tr", row.state === "unreconciled" ? "bad" : null);
        tr.appendChild(el("td", null, row.locationName));
        tr.appendChild(el("td", "num", row.unreconciled ? "withheld" : String(row.qty)));
        tr.appendChild(el("td", "num", row.hasLevel ? String(row.level) : "—"));
        var st = el("td");
        st.appendChild(chipFor(row.state));
        tr.appendChild(st);
        tr.appendChild(el("td", "num", row.onOrder ? String(row.onOrder) : "—"));
        body.appendChild(tr);
      });
      table.appendChild(body);
      var wrap = el("div", "tablewrap");
      wrap.appendChild(table);
      out.appendChild(wrap);

      var row = el("div", "btnrow");
      var use = el("button", "btn primary", "Record this part used on a job");
      use.setAttribute("type", "button");
      use.addEventListener("click", function () {
        show("move");
        byId("m-kind").value = "consumption";
        onKindChange();
        byId("m-part").value = payload.part.code;
        if (currentVan()) byId("m-from").value = currentVan();
        byId("m-job").focus();
      });
      row.appendChild(use);
      out.appendChild(row);
    }).catch(fail);
  }

  byId("scan-go").addEventListener("click", runScan);
  byId("scan-clear").addEventListener("click", function () {
    byId("scan-code").value = "";
    clear(byId("scan-result"));
    byId("scan-code").focus();
  });
  byId("scan-code").addEventListener("keydown", function (event) {
    // A keyboard-wedge scanner finishes with Enter.
    if (event.key === "Enter") { event.preventDefault(); runScan(); }
  });

  /* ---------- record a movement ---------- */

  function kindInfo(kind) {
    var found = null;
    (state ? state.kinds : []).forEach(function (info) { if (info.kind === kind) found = info; });
    return found;
  }

  function onKindChange() {
    var kind = byId("m-kind").value;
    var info = kindInfo(kind);
    var isVoid = kind === "void";
    byId("m-from-field").hidden = !info || !info.from;
    byId("m-to-field").hidden = !info || !info.to;
    byId("m-job-field").hidden = kind !== "consumption";
    byId("m-reason-field").hidden = !(kind === "writeoff" || kind === "void" || byId("m-supersedes").value);
    byId("m-part").parentNode.hidden = isVoid;
    byId("m-qty").parentNode.parentNode.hidden = isVoid;

    var explain = {
      "receipt": "Stock arriving from a supplier. A receipt against a purchase order is recorded on the order itself, under Purchase orders, so the order's own arithmetic stays true.",
      "issue": "From the store onto a van. Nothing is created: the store goes down by what the van goes up by.",
      "transfer": "Van to van, when one technician passes a part to another.",
      "return": "Off a van, back into the store — an unused part going home.",
      "consumption": "Fitted on a job and gone. The job reference is what ties the cost to the work.",
      "writeoff": "Lost, damaged or scrapped. Stock does not leave a van by itself, so a reason is required.",
      "void": "Cancels an earlier entry that should never have been made. The entry stays in the register, struck through."
    };
    byId("m-explain").textContent = explain[kind] || "";
  }

  function saveMovement() {
    var kind = byId("m-kind").value;
    if (!kind) { flash("Say what happened.", "bad"); return; }
    var body = {
      kind: kind,
      part: byId("m-part").value,
      qty: Number(byId("m-qty").value) || 0,
      from: byId("m-from-field").hidden ? "" : byId("m-from").value,
      to: byId("m-to-field").hidden ? "" : byId("m-to").value,
      jobRef: byId("m-job-field").hidden ? "" : byId("m-job").value.trim(),
      reason: byId("m-reason").value.trim(),
      supersedes: byId("m-supersedes").value,
      occurredOn: byId("m-date").value,
      by: who()
    };
    if (kind === "void") { body.part = ""; body.qty = 0; body.from = ""; body.to = ""; }
    api("POST", "api/movement", body).then(function (saved) {
      flash("Recorded as " + saved.id + ": " + describe(saved) + ".", "ok");
      byId("m-qty").value = "1";
      byId("m-job").value = "";
      byId("m-reason").value = "";
      byId("m-supersedes").value = "";
      return refresh();
    }).catch(fail);
  }

  function describe(m) {
    if (m.kind === "void") return "entry " + m.supersedes + " cancelled";
    if (m.kind === "receipt") return m.qty + " × " + m.part + " into " + m.to;
    if (m.kind === "consumption") return m.qty + " × " + m.part + " used from " + m.from + " on job " + m.jobRef;
    if (m.kind === "writeoff") return m.qty + " × " + m.part + " written off from " + m.from;
    return m.qty + " × " + m.part + " from " + m.from + " to " + m.to;
  }

  byId("m-kind").addEventListener("change", onKindChange);
  byId("m-supersedes").addEventListener("change", onKindChange);
  byId("m-save").addEventListener("click", saveMovement);

  /* ---------- the register ---------- */

  function loadRegister() {
    return api("GET", "api/movements" + query({ limit: 300 })).then(function (payload) {
      var body = byId("register-table").tBodies[0];
      clear(body);
      payload.rows.forEach(function (row) {
        var tr = el("tr", row.corrected ? "struck" : (row.discrepancy ? "bad" : null));
        var id = el("td", "mono");
        id.appendChild(document.createTextNode(row.id));
        if (row.corrected) id.appendChild(el("span", "sub2", "corrected by " + row.correctedBy));
        if (row.supersedes) id.appendChild(el("span", "sub2", "corrects " + row.supersedes));
        tr.appendChild(id);
        tr.appendChild(el("td", "mono", row.occurredOn));
        tr.appendChild(el("td", "mono", (row.recordedAt || "").slice(0, 16).replace("T", " ")));
        var what = el("td", "what");
        what.appendChild(document.createTextNode(row.kind));
        if (row.reason) what.appendChild(el("span", "sub2", row.reason));
        if (row.discrepancy) what.appendChild(el("span", "recline", row.discrepancy));
        tr.appendChild(what);
        var part = el("td", "part");
        if (row.part) {
          part.appendChild(document.createTextNode(row.part));
          part.appendChild(el("span", "sub2", row.partName));
        } else {
          part.appendChild(document.createTextNode("—"));
        }
        tr.appendChild(part);
        tr.appendChild(el("td", "num", row.qty ? String(row.qty) : "—"));
        tr.appendChild(el("td", null, row.fromName || "—"));
        tr.appendChild(el("td", null, row.toName || "—"));
        var ref = el("td", "mono");
        ref.textContent = row.jobRef || row.poRef || "—";
        if (row.poRef && row.poLine) ref.appendChild(el("span", "sub2", "line " + row.poLine));
        tr.appendChild(ref);
        tr.appendChild(el("td", null, row.by || "—"));
        body.appendChild(tr);
      });
      byId("register-empty").hidden = payload.rows.length > 0;
      return payload;
    });
  }

  /* ---------- reorder levels ---------- */

  function drawLevels() {
    var van = currentVan();
    var body = byId("levels-table").tBodies[0];
    clear(body);
    clear(byId("unwatched"));
    if (!van) {
      byId("levels-empty").hidden = false;
      byId("levels-empty").textContent = "Pick one van above: a reorder level belongs to a van, not to the firm.";
      return;
    }
    api("GET", "api/board" + query({ location: van })).then(function (payload) {
      var withLevel = payload.rows.filter(function (row) { return row.hasLevel; });
      withLevel.forEach(function (row) {
        var tr = el("tr");
        var part = el("td");
        part.appendChild(el("strong", null, row.part));
        part.appendChild(el("span", "sub2", row.partName));
        tr.appendChild(part);
        tr.appendChild(el("td", "num", String(row.level)));
        tr.appendChild(el("td", "num", row.topUpTo ? String(row.topUpTo) : "—"));
        tr.appendChild(el("td", "num", row.unreconciled ? "withheld" : String(row.qty)));
        var st = el("td");
        st.appendChild(chipFor(row.state));
        tr.appendChild(st);
        var acts = el("td", "acts");
        var clearBtn = el("button", "danger", "Clear");
        clearBtn.setAttribute("type", "button");
        clearBtn.addEventListener("click", function () {
          api("DELETE", "api/level" + query({ part: row.part, location: van })).then(function () {
            flash(row.part + " is no longer watched in " + row.locationName + ". It now reads as no level set, which is not the same as having enough.", "ok");
            return refresh();
          }).catch(fail);
        });
        acts.appendChild(clearBtn);
        tr.appendChild(acts);
        body.appendChild(tr);
      });
      byId("levels-empty").hidden = withLevel.length > 0;
      byId("levels-empty").textContent = "No reorder levels are set for this van at all. Until one is, this tool is not watching anything on it.";

      var unwatched = payload.rows.filter(function (row) { return row.state === "no-level-set"; });
      var box = byId("unwatched");
      if (!unwatched.length) {
        box.appendChild(el("p", "empty", "Every part recorded against this van has a reorder level."));
        return;
      }
      unwatched.forEach(function (row) {
        var card = el("div", "card2");
        var head = el("h4");
        head.appendChild(el("span", "ref", row.part));
        head.appendChild(el("span", "note2", row.partName + " · " + (row.unreconciled ? "balance withheld" : row.qty + " on hand")));
        card.appendChild(head);
        card.appendChild(el("p", null, "No reorder level is set for this part in this van, so nothing here will tell you when it runs low."));
        box.appendChild(card);
      });
    }).catch(fail);
  }

  byId("l-save").addEventListener("click", function () {
    var van = currentVan();
    if (!van) { flash("Pick the van this level belongs to.", "bad"); return; }
    var topUp = byId("l-topup").value.trim();
    api("PUT", "api/level", {
      location: van,
      part: byId("l-part").value,
      level: Number(byId("l-level").value) || 0,
      topUpTo: topUp === "" ? 0 : Number(topUp)
    }).then(function (saved) {
      flash("Reorder level for " + saved.part + " in " + van + " set to " + saved.level + ".", "ok");
      return refresh();
    }).catch(fail);
  });

  /* ---------- purchase orders ---------- */

  function drawDraft(suggestion) {
    var box = byId("o-draft");
    clear(box);
    var wrap = el("div", "draft");
    wrap.appendChild(el("h4", null, "Order for " + suggestion.locationName));

    if (!suggestion.lines.length) {
      wrap.appendChild(el("p", "empty", "Nothing to order for this van: no part on it is below its reorder level with a shortfall that an open order does not already cover."));
    } else {
      var table = el("table", "board");
      var head = el("thead");
      var hr = el("tr");
      ["Part", "Quantity", "Deliver to", "Derived from"].forEach(function (h, i) {
        hr.appendChild(el("th", i === 1 ? "num" : null, h));
      });
      head.appendChild(hr);
      table.appendChild(head);
      var body = el("tbody");
      suggestion.lines.forEach(function (line, index) {
        var tr = el("tr");
        var part = el("td");
        part.appendChild(el("strong", null, line.part));
        part.appendChild(el("span", "sub2", line.partName));
        tr.appendChild(part);
        var qty = el("td", "num");
        var input = el("input");
        input.setAttribute("type", "number");
        input.setAttribute("min", "1");
        input.setAttribute("step", "1");
        input.value = String(line.qty);
        input.addEventListener("change", function () { draftLines[index].qty = Number(input.value) || 0; });
        qty.appendChild(input);
        tr.appendChild(qty);
        tr.appendChild(el("td", null, suggestion.locationName));
        tr.appendChild(el("td", "basis", line.basis.note));
        body.appendChild(tr);
      });
      table.appendChild(body);
      var tw = el("div", "tablewrap");
      tw.appendChild(table);
      wrap.appendChild(tw);

      var sup = el("div", "sup");
      var supplierField = el("div", "field");
      var supplierLabel = el("label", null, "Supplier");
      supplierLabel.setAttribute("for", "o-supplier");
      supplierField.appendChild(supplierLabel);
      var supplierInput = el("input");
      supplierInput.setAttribute("type", "text");
      supplierInput.id = "o-supplier";
      supplierInput.setAttribute("placeholder", "who you are buying from");
      supplierField.appendChild(supplierInput);
      sup.appendChild(supplierField);

      var expectedField = el("div", "field");
      var expectedLabel = el("label", null, "Expected on");
      expectedLabel.setAttribute("for", "o-expected");
      expectedField.appendChild(expectedLabel);
      var expectedInput = el("input");
      expectedInput.setAttribute("type", "date");
      expectedInput.id = "o-expected";
      expectedField.appendChild(expectedInput);
      sup.appendChild(expectedField);
      wrap.appendChild(sup);

      var row = el("div", "btnrow");
      var place = el("button", "btn primary", "Place this order");
      place.setAttribute("type", "button");
      place.addEventListener("click", function () {
        api("POST", "api/order", {
          supplier: supplierInput.value.trim(),
          expectedOn: expectedInput.value,
          lines: draftLines.map(function (line) {
            return { part: line.part, qty: line.qty, dest: line.dest };
          })
        }).then(function (order) {
          flash("Order " + order.ref + " placed with " + order.supplier + ".", "ok");
          clear(byId("o-draft"));
          draftLines = [];
          return refresh().then(loadOrders);
        }).catch(fail);
      });
      row.appendChild(place);
      wrap.appendChild(row);
    }

    [["unwatched", "No reorder level is set for these in this van, so nothing was suggested for them."],
     ["unreconciled", "The balance of these cannot be trusted, so nothing was suggested for them. Put the register right first."],
     ["covered", "These are below their level, and an open order already covers the shortfall."]].forEach(function (pair) {
      var rows = suggestion[pair[0]] || [];
      if (!rows.length) return;
      var card = el("div", "card2" + (pair[0] === "unreconciled" ? " bad" : ""));
      card.appendChild(el("h4", null, pair[0] === "covered" ? "Already on order" : (pair[0] === "unwatched" ? "Not watched in this van" : "Unreconciled")));
      card.appendChild(el("p", null, pair[1]));
      var list = el("p", "sub2");
      list.textContent = rows.map(function (row) { return row.part + " (" + row.partName + ")"; }).join(" · ");
      card.appendChild(list);
      wrap.appendChild(card);
    });

    box.appendChild(wrap);
  }

  byId("o-suggest").addEventListener("click", function () {
    var van = currentVan();
    if (!van) { flash("Pick the van to work out an order for.", "bad"); return; }
    api("GET", "api/suggest" + query({ location: van })).then(function (suggestion) {
      draftLines = suggestion.lines.map(function (line) {
        return { part: line.part, qty: line.qty, dest: line.dest };
      });
      drawDraft(suggestion);
    }).catch(fail);
  });

  function loadOrders() {
    return api("GET", "api/orders").then(function (payload) {
      var box = byId("o-list");
      clear(box);
      byId("o-empty").hidden = payload.orders.length > 0;
      payload.orders.forEach(function (status) {
        var cls = status.order.cancelledOn ? "" : (status.open ? " open" : " done");
        var card = el("div", "card2" + cls);
        var head = el("h4");
        head.appendChild(el("span", "ref", status.order.ref));
        head.appendChild(document.createTextNode(status.order.supplier));
        head.appendChild(el("span", "note2", status.state + " · placed " + status.order.placedOn +
          (status.order.expectedOn ? " · expected " + status.order.expectedOn : "") + " · " + money(status.total)));
        card.appendChild(head);
        if (status.order.cancelReason) {
          card.appendChild(el("p", null, "Cancelled on " + status.order.cancelledOn + ": " + status.order.cancelReason));
        }

        var table = el("table", "board");
        var thead = el("thead");
        var hr = el("tr");
        ["Line", "Part", "Ordered", "Received", "Still to come", "Deliver to", "Derived from", ""].forEach(function (h, i) {
          hr.appendChild(el("th", (i >= 2 && i <= 4) ? "num" : null, h));
        });
        thead.appendChild(hr);
        table.appendChild(thead);
        var body = el("tbody");
        status.lines.forEach(function (ls) {
          var tr = el("tr");
          tr.appendChild(el("td", "mono", String(ls.index)));
          var part = el("td");
          part.appendChild(el("strong", null, ls.line.part));
          part.appendChild(el("span", "sub2", ls.line.partName));
          tr.appendChild(part);
          tr.appendChild(el("td", "num", String(ls.line.qty)));
          tr.appendChild(el("td", "num", String(ls.received)));
          tr.appendChild(el("td", "num", String(ls.outstanding)));
          tr.appendChild(el("td", null, ls.line.dest));
          tr.appendChild(el("td", "basis", ls.line.basis.note));
          var acts = el("td", "acts");
          if (status.open && ls.outstanding > 0) {
            var input = el("input");
            input.setAttribute("type", "number");
            input.setAttribute("min", "1");
            input.setAttribute("max", String(ls.outstanding));
            input.setAttribute("step", "1");
            input.value = String(ls.outstanding);
            input.className = "recvqty";
            acts.appendChild(input);
            var receive = el("button", null, "Received");
            receive.setAttribute("type", "button");
            receive.addEventListener("click", function () {
              api("POST", "api/order/receive", {
                ref: status.order.ref, line: ls.index,
                qty: Number(input.value) || 0, occurredOn: byId("m-date").value, by: who()
              }).then(function (saved) {
                flash("Recorded " + saved.qty + " × " + saved.part + " into " + saved.to + " against " + status.order.ref + ".", "ok");
                return refresh().then(loadOrders);
              }).catch(fail);
            });
            acts.appendChild(receive);
          }
          tr.appendChild(acts);
          body.appendChild(tr);
        });
        table.appendChild(body);
        var tw = el("div", "tablewrap");
        tw.appendChild(table);
        card.appendChild(tw);

        var row = el("div", "btnrow");
        var csv = el("a", "btn ghost", "Download as CSV");
        csv.setAttribute("href", "api/order.csv" + query({ ref: status.order.ref }));
        row.appendChild(csv);
        if (status.open) {
          var cancel = el("button", "btn ghost", "Cancel this order");
          cancel.setAttribute("type", "button");
          cancel.addEventListener("click", function () {
            var reason = window.prompt("Why is " + status.order.ref + " being cancelled? What has already been received against it stays received.");
            if (!reason) return;
            api("POST", "api/order/cancel", { ref: status.order.ref, reason: reason }).then(function () {
              flash(status.order.ref + " cancelled.", "ok");
              return refresh().then(loadOrders);
            }).catch(fail);
          });
          row.appendChild(cancel);
        }
        card.appendChild(row);
        box.appendChild(card);
      });
      return payload;
    });
  }

  /* ---------- jobs ---------- */

  function loadJobs() {
    return api("GET", "api/jobs").then(function (payload) {
      var box = byId("jobs-list");
      clear(box);
      byId("jobs-empty").hidden = payload.jobs.length > 0;
      payload.jobs.forEach(function (job) {
        var card = el("div", "card2" + (job.unreconciled ? " bad" : ""));
        var head = el("h4");
        head.appendChild(el("span", "ref", job.ref));
        head.appendChild(el("span", "note2", job.items + " item" + (job.items === 1 ? "" : "s") +
          " · " + money(job.partsCost) + " in parts · " + job.vans.join(", ") +
          (job.firstOn ? " · " + job.firstOn + (job.lastOn !== job.firstOn ? " to " + job.lastOn : "") : "")));
        card.appendChild(head);
        if (job.unreconciled) {
          card.appendChild(el("p", "recline", "One of this job's entries took more stock off a van than the register says was on it. The cost above is not reliable until that is put right."));
        }
        var table = el("table", "board");
        var thead = el("thead");
        var hr = el("tr");
        ["Part", "Qty", "Cost each", "Cost", "Off", "Day", "Entry"].forEach(function (h, i) {
          hr.appendChild(el("th", (i >= 1 && i <= 3) ? "num" : null, h));
        });
        thead.appendChild(hr);
        table.appendChild(thead);
        var body = el("tbody");
        job.lines.forEach(function (line) {
          var tr = el("tr", line.corrected ? "struck" : null);
          var part = el("td", "part");
          part.appendChild(el("strong", null, line.part));
          part.appendChild(el("span", "sub2", line.partName + (line.corrected ? " · corrected by a later entry, not counted" : "")));
          tr.appendChild(part);
          tr.appendChild(el("td", "num", String(line.qty)));
          tr.appendChild(el("td", "num", money(line.costEach)));
          tr.appendChild(el("td", "num", money(line.cost)));
          tr.appendChild(el("td", null, line.fromName));
          tr.appendChild(el("td", "mono", line.occurredOn));
          tr.appendChild(el("td", "mono", line.movementId));
          body.appendChild(tr);
        });
        table.appendChild(body);
        var tw = el("div", "tablewrap");
        tw.appendChild(table);
        card.appendChild(tw);
        var row = el("div", "btnrow");
        var csv = el("a", "btn ghost", "Download this job as CSV");
        csv.setAttribute("href", "api/job.csv" + query({ ref: job.ref }));
        row.appendChild(csv);
        card.appendChild(row);
        box.appendChild(card);
      });
      return payload;
    });
  }

  /* ---------- reconciliation ---------- */

  function loadReconciliation() {
    return api("GET", "api/reconciliation").then(function (payload) {
      var box = byId("recon-list");
      clear(box);
      byId("recon-empty").hidden = payload.discrepancies.length > 0;
      payload.discrepancies.forEach(function (d) {
        var card = el("div", "card2 bad");
        var head = el("h4");
        head.appendChild(el("span", "ref", d.movementId));
        head.appendChild(document.createTextNode(d.locationName));
        head.appendChild(el("span", "note2", d.short + " short of " + d.taken + " × " + d.part + " on " + d.occurredOn));
        card.appendChild(head);
        card.appendChild(el("p", null, d.note));
        box.appendChild(card);
      });
      return payload;
    });
  }

  function drawBanner() {
    var banner = byId("recbanner");
    var n = state.counts.discrepancies;
    banner.hidden = !n;
    if (n) {
      banner.textContent = n + (n === 1 ? " movement takes" : " movements take") +
        " more stock off a van than the register says was on it. Those balances are being withheld, not guessed — see Reconciliation.";
    }
  }

  /* ---------- parts, vans and settings ---------- */

  function drawVans() {
    var body = byId("vans-table").tBodies[0];
    clear(body);
    state.locations.forEach(function (loc) {
      var tr = el("tr");
      tr.appendChild(el("td", "mono", loc.id));
      tr.appendChild(el("td", null, loc.name + (loc.retired ? " · retired" : "")));
      tr.appendChild(el("td", null, loc.kind === "warehouse" ? "store" : "van"));
      tr.appendChild(el("td", null, loc.technician || "—"));
      tr.appendChild(el("td", null, loc.trade || "—"));
      var acts = el("td", "acts");
      var edit = el("button", null, "Edit");
      edit.setAttribute("type", "button");
      edit.addEventListener("click", function () {
        byId("v-id").value = loc.id;
        byId("v-name").value = loc.name;
        byId("v-kind").value = loc.kind;
        byId("v-tech").value = loc.technician || "";
        byId("v-trade").value = loc.trade || "";
        byId("v-retired").value = loc.retired ? "yes" : "no";
      });
      acts.appendChild(edit);
      var del = el("button", "danger", "Delete");
      del.setAttribute("type", "button");
      del.addEventListener("click", function () {
        api("DELETE", "api/location" + query({ id: loc.id })).then(function () {
          flash(loc.id + " removed.", "ok");
          return refresh();
        }).catch(fail);
      });
      acts.appendChild(del);
      tr.appendChild(acts);
      body.appendChild(tr);
    });
  }

  function drawParts() {
    var body = byId("parts-table").tBodies[0];
    clear(body);
    state.parts.forEach(function (part) {
      var tr = el("tr");
      tr.appendChild(el("td", "mono", part.code));
      tr.appendChild(el("td", null, part.name + (part.retired ? " · retired" : "")));
      tr.appendChild(el("td", null, part.unit));
      tr.appendChild(el("td", "num", money(part.cost)));
      tr.appendChild(el("td", null, part.category || "—"));
      var acts = el("td", "acts");
      var edit = el("button", null, "Edit");
      edit.setAttribute("type", "button");
      edit.addEventListener("click", function () {
        byId("p-code").value = part.code;
        byId("p-name").value = part.name;
        byId("p-unit").value = part.unit;
        byId("p-cost").value = money(part.cost).replace(state.symbol, "");
        byId("p-category").value = part.category || "";
        byId("p-retired").value = part.retired ? "yes" : "no";
      });
      acts.appendChild(edit);
      var del = el("button", "danger", "Delete");
      del.setAttribute("type", "button");
      del.addEventListener("click", function () {
        api("DELETE", "api/part" + query({ code: part.code })).then(function () {
          flash(part.code + " removed.", "ok");
          return refresh();
        }).catch(fail);
      });
      acts.appendChild(del);
      tr.appendChild(acts);
      body.appendChild(tr);
    });
    byId("parts-empty").hidden = state.parts.length > 0;
  }

  byId("v-save").addEventListener("click", function () {
    api("PUT", "api/location", {
      id: byId("v-id").value,
      name: byId("v-name").value,
      kind: byId("v-kind").value,
      technician: byId("v-tech").value,
      trade: byId("v-trade").value,
      retired: byId("v-retired").value === "yes"
    }).then(function (saved) {
      flash(saved.name + " saved.", "ok");
      byId("v-id").value = "";
      byId("v-name").value = "";
      return refresh();
    }).catch(fail);
  });

  byId("v-starter").addEventListener("click", function () {
    api("POST", "api/starter", {}).then(function () {
      flash("A store and two vans have been added. Rename them to match yours, then add your parts.", "ok");
      return refresh();
    }).catch(fail);
  });

  byId("p-save").addEventListener("click", function () {
    api("PUT", "api/part", {
      code: byId("p-code").value,
      name: byId("p-name").value,
      unit: byId("p-unit").value,
      cost: byId("p-cost").value,
      category: byId("p-category").value,
      retired: byId("p-retired").value === "yes"
    }).then(function (saved) {
      flash(saved.code + " saved.", "ok");
      byId("p-code").value = "";
      byId("p-name").value = "";
      byId("p-cost").value = "";
      return refresh();
    }).catch(fail);
  });

  byId("lbl-show").addEventListener("click", function () {
    var code = byId("lbl-part").value;
    var out = byId("lbl-out");
    clear(out);
    if (!code) { flash("Pick a part to print a label for.", "bad"); return; }
    var img = el("img");
    img.setAttribute("src", "api/label.svg" + query({ code: code, location: currentVan() }));
    img.setAttribute("alt", "Code 128 bin label for part " + code);
    out.appendChild(img);
    out.appendChild(el("p", "hint", "Print at 100% scale. This encoder has not been checked against a physical scanner — scan one with your own reader before you rely on it."));
  });

  byId("f-save").addEventListener("click", function () {
    api("PUT", "api/settings", {
      name: byId("f-name").value,
      currency: byId("f-currency").value,
      notes: byId("f-notes").value
    }).then(function () {
      flash("Settings saved.", "ok");
      return refresh();
    }).catch(fail);
  });

  /* ---------- wiring ---------- */

  function drawSelects() {
    fillSelect(byId("van"), locationOptions("— every van and the store —"), true);
    fillSelect(byId("m-part"), partOptions(), true);
    fillSelect(byId("l-part"), partOptions(), true);
    fillSelect(byId("lbl-part"), partOptions(), true);
    fillSelect(byId("m-from"), locationOptions(), true);
    fillSelect(byId("m-to"), locationOptions(), true);
    fillSelect(byId("m-kind"), (state.kinds || []).map(function (info) {
      return [info.kind, info.label];
    }), true);
    byId("f-name").value = state.firm.name || "";
    byId("f-currency").value = state.firm.currency || "INR";
    byId("f-notes").value = state.firm.notes || "";
    byId("p-cost-sym").textContent = state.symbol;
    byId("p-cost-hint").textContent = "in " + state.firm.currency + ", two decimal places — held as whole " + state.minorName;
    byId("data-file").textContent = state.dataFile.split("/").pop();
    byId("data-file-full").textContent = state.dataFile;
  }

  function drawSupersedes() {
    return api("GET", "api/movements" + query({ limit: 60 })).then(function (payload) {
      var options = [["", "— this is not a correction —"]];
      payload.rows.forEach(function (row) {
        if (row.corrected) return;
        options.push([row.id, row.id + " · " + row.occurredOn + " · " + row.describe]);
      });
      fillSelect(byId("m-supersedes"), options, true);
    });
  }

  function refresh() {
    return api("GET", "api/state").then(function (fresh) {
      state = fresh;
      drawSelects();
      drawVans();
      drawParts();
      drawBanner();
      return drawSupersedes();
    }).then(function () {
      var open = null;
      tabs.forEach(function (button) {
        if (button.getAttribute("aria-pressed") === "true") open = button.getAttribute("data-tab");
      });
      if (open === "board") return loadBoard();
      if (open === "register") return loadRegister();
      if (open === "levels") { drawLevels(); return null; }
      if (open === "orders") return loadOrders();
      if (open === "jobs") return loadJobs();
      if (open === "reconcile") return loadReconciliation();
      return null;
    });
  }

  byId("van").addEventListener("change", function () {
    var open = null;
    tabs.forEach(function (button) {
      if (button.getAttribute("aria-pressed") === "true") open = button.getAttribute("data-tab");
    });
    if (open === "levels") drawLevels();
    else if (open === "board") loadBoard().catch(fail);
  });

  api("GET", "api/state").then(function (fresh) {
    state = fresh;
    byId("m-date").value = fresh.today;
    drawSelects();
    drawVans();
    drawParts();
    drawBanner();
    onKindChange();
    return drawSupersedes().then(loadBoard);
  }).catch(function (err) {
    flash("The tool could not be reached: " + (err.message || err), "bad");
  });
})();
