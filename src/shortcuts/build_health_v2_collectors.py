#!/usr/bin/env python3
"""Generate a loop-free V2 metric collector from an exported Find action."""
import argparse
import copy
import json
import plistlib
import uuid
from pathlib import Path

METRICS = {
    "activeEnergy": ("Active Energy", "Active Calories"),
    "sleep": ("Sleep", "Sleep"),
    "mindfulMinute": ("Mindful Minutes", "Mindful Session"),
    "heartRate": ("Heart Rate", "Heart Rate"),
    "restingEnergy": ("Resting Energy", "Resting Calories"),
    "heartRateVariability": ("Heart Rate Variability", "Heart Rate Variability"),
    "restingHeartRate": ("Resting Heart Rate", "Resting Heart Rate"),
    "wristTemperature": ("Wrist Temperature", "Sleep Wrist Temperature"),
}

ADDITIONAL_METRICS = {"heartRateVariability", "restingHeartRate", "wristTemperature"}

FIELDS = {
    "value": "Value", "startDate": "Start Date", "endDate": "End Date",
    "type": "Type", "unit": "Unit", "duration": "Duration",
    "source": "Source", "name": "Name",
}

def uid():
    return str(uuid.uuid4()).upper()

def action(name, **params):
    params.setdefault("UUID", uid())
    return {
        "WFWorkflowActionIdentifier": f"is.workflow.actions.{name}",
        "WFWorkflowActionParameters": params,
    }

def ref(a, name):
    return {
        "Type": "ActionOutput",
        "OutputName": name,
        "OutputUUID": a["WFWorkflowActionParameters"]["UUID"],
    }

def attachment(a, name):
    return {"WFSerializationType": "WFTextTokenAttachment", "Value": ref(a, name)}

def workflow():
    return {
        "WFWorkflowActions": [],
        "WFWorkflowName": "Healthcare Collector V2",
        "WFWorkflowClientVersion": "2700.0.4",
        "WFWorkflowMinimumClientVersion": 900,
        "WFWorkflowMinimumClientVersionString": "900",
        "WFWorkflowHasOutputFallback": False,
        "WFWorkflowIcon": {"WFWorkflowIconGlyphNumber": 61440, "WFWorkflowIconStartColor": 431817727},
        "WFWorkflowImportQuestions": [],
        "WFWorkflowInputContentItemClasses": [],
        "WFWorkflowOutputContentItemClasses": [],
        "WFWorkflowTypes": [],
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

def setvalue(dictionary_action, key, value, output_name):
    return action("setvalueforkey",
                  WFDictionary=attachment(dictionary_action, "Dictionary"),
                  WFDictionaryKey=token(key),
                  WFDictionaryValue=variable_text(ref(value, output_name)))

def serialize(d, name="Dictionary"):
    return action("gettext", WFTextActionText=variable_text(ref(d, name)))

def iso_date(details, name):
    return action("format.date", WFDate=variable_text(ref(details, name)),
                  WFDateFormatStyle="Custom", WFDateFormat="yyyy-MM-dd'T'HH:mm:ssXXXXX",
                  WFDateFormatString="yyyy-MM-dd'T'HH:mm:ssXXXXX")

def text_literal(s):
    return action("gettext", WFTextActionText=token(s))

def payload_actions(metric):
    sample = {"WFSerializationType": "WFTextTokenAttachment",
              "Value": {"Type": "ExtensionInput"}}
    # In an empty input, return a complete, empty payload rather than attempting
    # property access on an absent sample or inventing a record.
    group = uid()
    check = action("conditional", GroupingIdentifier=group, WFControlFlowMode=0,
                   WFCondition=100, WFInput={"Type":"Variable","Variable":sample})
    d = dictionary({"metric":metric})
    actions = [check,d]
    for key, prop in FIELDS.items():
        # The existing category collectors store empty unit and source.
        # Omit those columns to avoid empty lists becoming input prompts;
        # the backend restores the legacy representation.
        if key in ("unit", "source") and metric in ("sleep", "mindfulMinute"):
            continue
        # Mindful sessions are durations, not quantities. The legacy
        # backend converted the missing Value to zero.
        if key == "value" and metric == "mindfulMinute":
            continue
        detail=action("properties.health.quantity",WFContentItemPropertyName=prop,WFInput=sample)
        actions.append(detail)
        if key in ("startDate","endDate"):
            detail=iso_date(detail,prop)
            actions.append(detail)
            prop="Formatted Date"
        next_d=setvalue(d,key,detail,prop)
        actions.append(next_d)
        d=next_d
    actions.append(serialize(d))
    actions.append(action("conditional",GroupingIdentifier=group,WFControlFlowMode=1))
    actions.append(text_literal(json.dumps({"metric":metric,**{k:[] for k in FIELDS}},separators=(",",":"))))
    end=action("conditional",GroupingIdentifier=group,WFControlFlowMode=2)
    actions.append(end)
    # End If returns the JSON string. It is sent by the existing caller, not here.
    return actions

def bind_sample(obj, health):
    if isinstance(obj, dict):
        if obj.get("Type") == "ExtensionInput":
            return ref(health,"Health Samples")
        return {k:bind_sample(v,health) for k,v in obj.items()}
    if isinstance(obj,list):
        return [bind_sample(x,health) for x in obj]
    return obj

def original_find(root, metric, expected_type):
    template = "heartRate" if metric in ADDITIONAL_METRICS else metric
    w = plistlib.loads((root / template / "Shortcut.wflow").read_bytes())
    find_actions = [a for a in w["WFWorkflowActions"]
                    if a["WFWorkflowActionIdentifier"] == "is.workflow.actions.filter.health.quantity"]
    assert len(find_actions) == 1
    find = copy.deepcopy(find_actions[0])
    p = find["WFWorkflowActionParameters"]
    filters = p["WFContentItemFilter"]["Value"]["WFActionParameterFilterTemplates"]
    if metric in ADDITIONAL_METRICS:
        # Start from the verified Heart Rate action. Use a 30-day lookback for
        # these low-volume metrics to build a personal baseline; the V2
        # server deduplicates repeated samples.
        assert filters[0]["Values"]["Enumeration"]["Value"] == "Heart Rate"
        filters[0]["Values"]["Enumeration"]["Value"] = expected_type
        assert filters[1]["Property"] == "Start Date"
        filters[1]["Values"]["Number"] = "30"
    else:
        assert filters[0]["Values"]["Enumeration"]["Value"] == expected_type
    assert p.get("WFContentItemLimitEnabled", False) is False
    p["UUID"] = uid()  # preserve query parameters, not legacy references
    return find

def make(root, const_id, selected):
    w = workflow()
    label, expected_type = METRICS[selected]
    w["WFWorkflowName"] = label + " Collector V2"
    key=text_literal("url")
    get_url=action("runworkflow", WFWorkflow={"workflowIdentifier":const_id,
        "workflowName":"Collector Const","isSelf":False},
        WFWorkflowName="Collector Const", WFInput=attachment(key,"Text"))
    old=text_literal("")
    old["WFWorkflowActionParameters"]["WFTextActionText"]=variable_text(ref(get_url,"Shortcut Result"))
    old_text=variable_text(ref(old,"Text"))
    raw_url=variable_text(ref(get_url,"Shortcut Result"))
    replaced=action("text.replace", WFReplaceTextFind=r"(?<!/v2)/healthcare-collect$",
        WFReplaceTextReplace="/v2/healthcare-collect", WFReplaceTextRegularExpression=True,
        WFReplaceTextCaseSensitive=True, WFInput=raw_url, text=raw_url)
    guard_id=uid()
    guard=action("conditional",GroupingIdentifier=guard_id,WFControlFlowMode=0,WFCondition=5,
        WFConditionalActionString=old_text,
        WFInput={"Type":"Variable","Variable":attachment(replaced,"Updated Text")})
    actions=[key,get_url,old,replaced,guard]
    find=original_find(root,selected,expected_type)
    actions += [find]+bind_sample(payload_actions(selected),find)
    body=actions[-1]
    headers=dictionary({"Content-Type":"application/json"})["WFWorkflowActionParameters"]["WFItems"]
    empty=dictionary({})["WFWorkflowActionParameters"]["WFItems"]
    send=action("downloadurl",WFURL=variable_text(ref(replaced,"Updated Text")),
        WFHTTPMethod="POST",WFHTTPBodyType="File",WFHTTPHeaders=headers,
        WFFormValues=empty,WFRequestVariable=attachment(body,"If Result"))
    actions.append(send)
    actions += [action("conditional",GroupingIdentifier=guard_id,WFControlFlowMode=1),
                action("showresult",Text=token("V2 URL did not match the existing legacy route. No data sent.")),
                action("conditional",GroupingIdentifier=guard_id,WFControlFlowMode=2)]
    w["WFWorkflowActions"]=actions
    return w

if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("originals", type=Path)
    parser.add_argument("collector_const_id")
    parser.add_argument("output", type=Path)
    parser.add_argument("--metric", required=True, choices=METRICS)
    args = parser.parse_args()
    args.output.write_bytes(plistlib.dumps(make(args.originals, args.collector_const_id, args.metric)))
