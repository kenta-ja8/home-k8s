#!/usr/bin/env python3
"""Local-only comparison, using a single Health query for both paths.

Uses no network, Health writes, clipboard, or file writes on iPhone.
Reports timings, counts, and serialized character counts, not sample values.
The row-loop path is representative, not an export of the old shortcut.
"""
import plistlib
import sys
from pathlib import Path
from build_health_v2_probe import build, action, ref, attachment, count, uid

FIELDS = {
    "value": "Value", "startDate": "Start Date", "endDate": "End Date",
    "type": "Type", "unit": "Unit", "duration": "Duration",
    "source": "Source", "name": "Name",
}


def token(text="", refs=None):
    return {"WFSerializationType": "WFTextTokenString",
            "Value": {"string": text, "attachmentsByRange": refs or {}}}


def variable_text(v):
    return token("\ufffc", {"{0, 1}": v})


def dictionary(fields):
    items = []
    for k, v in fields.items():
        items.append({"WFItemType": 0, "WFKey": token(k),
                      "WFValue": token(v) if isinstance(v, str) else variable_text(v)})
    return action("dictionary", WFItems={
        "WFSerializationType": "WFDictionaryFieldValue",
        "Value": {"WFDictionaryFieldValueItems": items},
    })


def date():
    return action("date", WFDateActionMode="Current Date")


def elapsed(start, end):
    return action("gettimebetweendates",
                  WFInput=variable_text(ref(end, "Date")),
                  WFTimeUntilFromDate=variable_text(ref(start, "Date")),
                  WFTimeUntilUnit="Seconds")


def setvalue(dictionary_action, key, value, output_name):
    return action("setvalueforkey",
                  WFDictionary=attachment(dictionary_action, "Dictionary"),
                  WFDictionaryKey=token(key),
                  WFDictionaryValue=variable_text(ref(value, output_name)))


def serialize(d, name="Dictionary"):
    return action("gettext", WFTextActionText=variable_text(ref(d, name)))


def chars(text_action):
    a = count(text_action, "Text")
    a["WFWorkflowActionParameters"]["WFCountType"] = "Characters"
    return a


def summary(title, lines, footer=""):
    s = title + "\n"
    mapping = {}
    for label, a, name in lines:
        s += label + ": "
        mapping[f"{{{len(s)}, 1}}"] = ref(a, name)
        s += "\ufffc\n"
    s += footer
    return action("showresult", Text=token(s, mapping))


def make(limit=500):
    w = build()
    w["WFWorkflowName"] = "Heart Rate Collector V2 Benchmark"
    health = w["WFWorkflowActions"][0]
    health["WFWorkflowActionParameters"]["WFContentItemLimitNumber"] = limit
    # A single Find, followed by both processing paths using exactly its output.
    t0 = date()
    t1 = date()
    find_time = elapsed(t0, t1)
    total = count(health, "Health Samples")
    actions = [t0, health, t1, find_time, total]

    # V2: bulk extract fields and populate one dictionary with arrays.
    start = date()
    actions.append(start)
    d = dictionary({"metric": "heartRate"})
    actions.append(d)
    detail_actions = {}
    for k, prop in FIELDS.items():
        detail = action("properties.health.quantity", WFContentItemPropertyName=prop,
                        WFInput=attachment(health, "Health Samples"))
        detail_actions[k] = detail
        new_d = setvalue(d, k, detail, prop)
        actions.extend([detail, new_d])
        d = new_d
    encoded = serialize(d)
    size = chars(encoded)
    end = date()
    v2_time = elapsed(start, end)
    actions.extend([encoded, size, end, v2_time])

    # Test that the serialized JSON can actually be parsed and its arrays
    # still have the expected cardinality, not merely the source property lists.
    parsed = action("detect.dictionary", WFInput=attachment(encoded, "Text"))
    actions.append(parsed)
    lines = [("Samples", total, "Count"), ("Find seconds", find_time, "Time Between Dates"),
             ("V2 seconds", v2_time, "Time Between Dates"), ("JSON characters", size, "Count")]
    for k in FIELDS:
        value = action("getvalueforkey", WFInput=attachment(parsed, "Dictionary"),
                       WFGetDictionaryValueType="Value", WFDictionaryKey=token(k))
        n = count(value, "Dictionary Value")
        actions.extend([value, n])
        lines.append((k, n, "Count"))
    actions.append(summary("V2 benchmark", lines, "Dismiss to run the row-loop comparison."))

    # V1-style one dictionary per sample, directly accessing its properties.
    # The original shortcut is not changed or invoked.
    start_old = date()
    group = uid()
    loop = action("repeat.each", GroupingIdentifier=group, WFControlFlowMode=0,
                  WFInput=attachment(health, "Health Samples"))
    row = dictionary({k: {
        "Type": "Variable", "VariableName": "Repeat Item",
        "Aggrandizements": [{"Type": "WFPropertyVariableAggrandizement",
                             "PropertyName": prop}],
    } for k, prop in FIELDS.items()})
    endloop = action("repeat.each", GroupingIdentifier=group, WFControlFlowMode=2)
    old_base = dictionary({})
    old_body = setvalue(old_base, "heartRateItems", endloop, "Repeat Results")
    old_json = serialize(old_body)
    old_size = chars(old_json)
    end_old = date()
    old_time = elapsed(start_old, end_old)
    row_count = count(endloop, "Repeat Results")
    actions.extend([start_old, loop, row, endloop, old_base, old_body, old_json,
                    old_size, end_old, old_time, row_count])
    actions.append(summary("Row-loop benchmark", [
        ("Samples", total, "Count"), ("Rows", row_count, "Count"),
        ("V1-style seconds", old_time, "Time Between Dates"),
        ("V2 seconds", v2_time, "Time Between Dates"), ("JSON characters", old_size, "Count"),
    ], "No data was sent. Compare times; row-loop shape is representative."))
    w["WFWorkflowActions"] = actions
    return w


if __name__ == "__main__":
    Path(sys.argv[1]).write_bytes(plistlib.dumps(make(int(sys.argv[2]) if len(sys.argv) > 2 else 500)))
