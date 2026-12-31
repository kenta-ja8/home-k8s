#!/usr/bin/env python3
"""Generate a reusable loop-free request-body builder for a single Health metric.

Invoke as a sub-shortcut with the native Find Health Samples result as input,
preserving the original query/period. Does not send or modify health data.
"""
import json
import plistlib
import sys
from pathlib import Path
from build_health_v2_probe import build, action, ref, attachment, uid
from build_health_v2_benchmark import FIELDS, dictionary, setvalue, serialize, token
from build_health_v2_validation import iso_date, text_literal

METRICS = {
    "heartRate": "Heart Rate", "sleep": "Sleep",
    "activeEnergy": "Active Energy", "restingEnergy": "Resting Energy",
    "mindfulMinute": "Mindful Minute",
}

def make(metric):
    if metric not in METRICS:
        raise ValueError("Unknown metric")
    w = build()
    w["WFWorkflowName"] = METRICS[metric] + " V2 Payload"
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
    w["WFWorkflowActions"]=actions
    return w

if __name__=="__main__":
    Path(sys.argv[2]).write_bytes(plistlib.dumps(make(sys.argv[1])))
