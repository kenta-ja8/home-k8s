#!/usr/bin/env python3
"""Generate per-metric or consolidated V2 collectors preserving the original Find Health Samples actions.

The original exports and Collector Const identifier are local inputs, not
committed. Only the first Find action is copied from each original. Keep five
independent bulk POSTs, no per-sample loop, and preserve original metric order.
"""
import argparse
import copy
import plistlib
from pathlib import Path
from build_health_v2_probe import action, ref, attachment, uid
from build_health_v2_benchmark import dictionary, variable_text, summary, token
from build_health_v2_validation import text_literal, getkey
from build_health_v2_payload import make as payload
from build_heart_rate_v2_collector import bind_sample

METRICS = [
    ("activeEnergy", "Active Energy", "Active Calories"),
    ("sleep", "Sleep", "Sleep"),
    ("mindfulMinute", "Mindful Minutes", "Mindful Session"),
    ("heartRate", "Heart Rate", "Heart Rate"),
    ("restingEnergy", "Resting Energy", "Resting Calories"),
]

def original_find(root, metric, expected_type):
    w = plistlib.loads((root / metric / "Shortcut.wflow").read_bytes())
    find = copy.deepcopy(w["WFWorkflowActions"][0])
    assert find["WFWorkflowActionIdentifier"] == "is.workflow.actions.filter.health.quantity"
    p = find["WFWorkflowActionParameters"]
    filters = p["WFContentItemFilter"]["Value"]["WFActionParameterFilterTemplates"]
    assert filters[0]["Values"]["Enumeration"]["Value"] == expected_type
    assert p.get("WFContentItemLimitEnabled", False) is False
    p["UUID"] = uid()  # preserve query parameters, not legacy references
    return find

def make(root, const_id, manual, selected=None):
    w = payload("heartRate")
    metrics = [m for m in METRICS if selected is None or m[0] == selected]
    if not metrics:
        raise ValueError("Unknown metric")
    w["WFWorkflowName"] = ("Healthcare Collector V2" if selected is None
                           else metrics[0][1] + " Collector V2")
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
    lines=[]
    for metric, label, expected_type in metrics:
        find=original_find(root,metric,expected_type)
        actions += [find]+bind_sample(payload(metric)["WFWorkflowActions"],find)
        body=actions[-1]
        headers=dictionary({"Content-Type":"application/json"})["WFWorkflowActionParameters"]["WFItems"]
        empty=dictionary({})["WFWorkflowActionParameters"]["WFItems"]
        send=action("downloadurl",WFURL=variable_text(ref(replaced,"Updated Text")),
            WFHTTPMethod="POST",WFHTTPBodyType="File",WFHTTPHeaders=headers,
            WFFormValues=empty,WFRequestVariable=attachment(body,"If Result"))
        actions.append(send)
        if manual:
            parsed=action("detect.dictionary",WFInput=attachment(send,"Contents of URL"))
            received=getkey(parsed,"received"); inserted=getkey(parsed,"inserted")
            actions += [parsed,received,inserted]
            lines += [(label+" received",received,"Dictionary Value"), (label+" inserted",inserted,"Dictionary Value")]
    if manual:
        actions.append(summary("Healthcare V2 results",lines,"Only counts displayed."))
    actions += [action("conditional",GroupingIdentifier=guard_id,WFControlFlowMode=1),
                action("showresult",Text=token("V2 URL did not match the existing legacy route. No data sent.")),
                action("conditional",GroupingIdentifier=guard_id,WFControlFlowMode=2)]
    w["WFWorkflowActions"]=actions
    return w

if __name__=="__main__":
    p=argparse.ArgumentParser()
    p.add_argument("originals",type=Path)
    p.add_argument("collector_const_id")
    p.add_argument("output",type=Path)
    p.add_argument("--manual",action="store_true")
    p.add_argument("--metric",choices=[m[0] for m in METRICS])
    a=p.parse_args()
    a.output.write_bytes(plistlib.dumps(make(a.originals,a.collector_const_id,a.manual,a.metric)))
