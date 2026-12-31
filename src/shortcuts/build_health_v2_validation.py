#!/usr/bin/env python3
"""Verify original data correspondence and wire shape locally on iPhone."""
import plistlib
import sys
from pathlib import Path
from build_health_v2_probe import build, action, ref, attachment, count, uid
from build_health_v2_benchmark import FIELDS, token, variable_text, dictionary, setvalue, serialize, summary

def match(text_action, pattern, name="Text"):
    return action("text.match", text=variable_text(ref(text_action, name)),
                  WFMatchTextPattern=pattern, WFMatchTextCaseSensitive=True)

def iso_date(details, name):
    return action("format.date", WFDate=variable_text(ref(details, name)),
                  WFDateFormatStyle="Custom", WFDateFormat="yyyy-MM-dd'T'HH:mm:ssXXXXX",
                  WFDateFormatString="yyyy-MM-dd'T'HH:mm:ssXXXXX")

def getkey(d, key):
    return action("getvalueforkey", WFInput=attachment(d, "Dictionary"),
                  WFGetDictionaryValueType="Value", WFDictionaryKey=token(key))

def text_fields(items):
    s = ""
    refs = {}
    for field, a, name in items:
        s += field + ":"
        refs[f"{{{len(s)}, 1}}"] = ref(a, name)
        s += "\ufffc\n"
    return action("gettext", WFTextActionText=token(s, refs))

def text_literal(s):
    return action("gettext", WFTextActionText=token(s))

def make():
    w = build()
    w["WFWorkflowName"] = "Heart Rate Collector V2 Validate Dates"
    health = w["WFWorkflowActions"][0]
    health["WFWorkflowActionParameters"]["WFContentItemLimitNumber"] = 10
    total = count(health, "Health Samples")
    d = dictionary({"metric": "heartRate"})
    actions = [health,total,d]
    for k, prop in FIELDS.items():
        detail = action("properties.health.quantity", WFContentItemPropertyName=prop,
                        WFInput=attachment(health, "Health Samples"))
        actions.append(detail)
        if k in ("startDate", "endDate"):
            detail = iso_date(detail, prop)
            actions.append(detail)
            prop = "Formatted Date"
        dnext = setvalue(d, k, detail, prop)
        actions.append(dnext)
        d = dnext
    encoded = serialize(d)
    parsed = action("detect.dictionary", WFInput=attachment(encoded,"Text"))
    actions += [encoded,parsed]
    # Guaranteed nonempty regex matches: one sentinel and at most one actual format.
    # This avoids an empty Match Text output prompting downstream actions.
    regex_input = action("gettext", WFTextActionText=token("\ufffc\n__WIRE_CHECK__", {"{0, 1}": ref(encoded, "Text")}))
    actions.append(regex_input)
    cols = {}
    lines = [("Samples", total, "Count")]
    # Whole-array regexes ensure all items, not just one, have the expected type/format.
    JSON_STRING = r'"(?:[^"\\]|\\.)*"'
    ISO = r'"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?(?:Z|[+-][0-9]{2}:[0-9]{2})"'
    DURATION = r'"(?:[0-9]+(?::[0-9]+){0,2})?"'
    for k in FIELDS:
        col = getkey(parsed, k)
        cols[k] = col
        pat = ISO if k in ("startDate","endDate") else DURATION if k=="duration" else JSON_STRING
        expression = '"'+k+r'"\s*:\s*\[\s*(?:'+pat+r'(?:\s*,\s*'+pat+r')*)?\s*\]'
        m = match(regex_input, r"__WIRE_CHECK__|" + expression)
        n = count(m, "Matches")
        colcount = count(col, "Dictionary Value")
        actions += [col,m,n,colcount]
        lines.append((k+" wire format",n,"Count"))
        if k in ("startDate", "endDate"):
            lines.append((k+" count",colcount,"Count"))
    actions.append(summary("V2 format validation", lines, "Expected: 2 for each wire format (1 means mismatch). Dismiss to compare rows."))
    # Compare each row's values after JSON normalization of the corresponding
    # one-sample data, in the same explicit field order (no dictionary key-order dependency).
    group = uid()
    loop = action("repeat.each", GroupingIdentifier=group, WFControlFlowMode=0,
                  WFInput=attachment(health, "Health Samples"))
    actions.append(loop)
    actual = dictionary({})
    actions.append(actual)
    sample = {"WFSerializationType":"WFTextTokenAttachment",
              "Value":{"Type":"Variable","VariableName":"Repeat Item"}}
    idx = variable_text({"Type":"Variable","VariableName":"Repeat Index"})
    for k, prop in FIELDS.items():
        detail = action("properties.health.quantity", WFContentItemPropertyName=prop, WFInput=sample)
        actions.append(detail)
        if k in ("startDate", "endDate"):
            detail = iso_date(detail, prop)
            actions.append(detail)
            prop = "Formatted Date"
        dnext = setvalue(actual,k,detail,prop)
        actions.append(dnext)
        actual = dnext
    actual_json = serialize(actual)
    actual_parsed = action("detect.dictionary",WFInput=attachment(actual_json,"Text"))
    actions += [actual_json,actual_parsed]
    left_items, right_items = [], []
    for k in FIELDS:
        one = getkey(actual_parsed,k)
        indexed = action("getitemfromlist",WFInput=attachment(cols[k],"Dictionary Value"),
                         WFItemSpecifier="Item At Index",WFItemIndex=idx)
        actions += [one,indexed]
        left_items.append((k,one,"Dictionary Value"))
        right_items.append((k,indexed,"Item from List"))
    left = text_fields(left_items)
    right = text_fields(right_items)
    actions += [left,right]
    conditional_id = uid()
    compare = action("conditional",GroupingIdentifier=conditional_id,WFControlFlowMode=0,
        WFCondition=4,WFConditionalActionString=variable_text(ref(right,"Text")),
        WFInput={"Type":"Variable","Variable":attachment(left,"Text")})
    otherwise = action("conditional",GroupingIdentifier=conditional_id,WFControlFlowMode=1)
    end_if = action("conditional",GroupingIdentifier=conditional_id,WFControlFlowMode=2)
    endloop = action("repeat.each",GroupingIdentifier=group,WFControlFlowMode=2)
    actions += [compare,text_literal("MATCH"),otherwise,text_literal("DIFFERENT"),end_if,endloop]
    result = action("gettext",WFTextActionText=token("\ufffc\nCHECK", {"{0, 1}":ref(endloop,"Repeat Results")}))
    matches = match(result,r"(?m)^(?:MATCH|CHECK)$")
    matched = count(matches,"Matches")
    actions += [result,matches,matched]
    lines.append(("Matching rows + 1",matched,"Count"))
    actions.append(summary("V2 wire validation",lines,
        "Expected: 2 for each wire format; Matching rows + 1 = Samples + 1. No personal data shown or sent."))
    w["WFWorkflowActions"]=actions
    return w

if __name__=="__main__":
    Path(sys.argv[1]).write_bytes(plistlib.dumps(make()))
