#!/usr/bin/env python3
"""Standalone heart-rate collector using today's samples (no sample cap).
Reuse existing Collector Const URL; rewrite only the legacy path suffix.
Generate only after the server supports /v2/healthcare-collect.
The old collector and its automation stay unchanged until a manual test passes.
"""
import argparse
import plistlib
from pathlib import Path
from build_health_v2_probe import build, action, ref, attachment, uid
from build_health_v2_benchmark import dictionary, token, variable_text, summary
from build_health_v2_validation import text_literal, getkey
from build_health_v2_payload import make as payload

def bind_sample(obj, health):
    if isinstance(obj, dict):
        if obj.get("Type") == "ExtensionInput":
            return ref(health,"Health Samples")
        return {k:bind_sample(v,health) for k,v in obj.items()}
    if isinstance(obj,list):
        return [bind_sample(x,health) for x in obj]
    return obj

def make(const_id, manual):
    w=payload("heartRate")
    w["WFWorkflowName"]="Heart Rate Collector V2" + (" Manual Test" if manual else "")
    find=build()["WFWorkflowActions"][0]
    params=find["WFWorkflowActionParameters"]
    params["WFContentItemLimitEnabled"]=False
    params.pop("WFContentItemLimitNumber",None)
    actions=[find]+bind_sample(w["WFWorkflowActions"],find)
    body=actions[-1]
    key=text_literal("url")
    get_url=action("runworkflow", WFWorkflow={"workflowIdentifier":const_id,
                  "workflowName":"Collector Const","isSelf":False},
                  WFWorkflowName="Collector Const", WFInput=attachment(key,"Text"))
    old=text_literal("")
    old["WFWorkflowActionParameters"]["WFTextActionText"]=variable_text(ref(get_url,"Shortcut Result"))
    old_text=variable_text(ref(old,"Text"))
    replaced=action("text.replace", WFReplaceTextFind=r"(?<!/v2)/healthcare-collect$",
        WFReplaceTextReplace="/v2/healthcare-collect",
        WFReplaceTextRegularExpression=True, WFReplaceTextCaseSensitive=True,
        WFInput=variable_text(ref(get_url,"Shortcut Result")),
        text=variable_text(ref(get_url,"Shortcut Result")))
    guard_id=uid()
    guard=action("conditional",GroupingIdentifier=guard_id,WFControlFlowMode=0,WFCondition=5,
        WFConditionalActionString=old_text,
        WFInput={"Type":"Variable","Variable":attachment(replaced,"Updated Text")})
    # The existing helper is the only source of the host. Never hardcode its URL.
    headers=dictionary({"Content-Type":"application/json"})["WFWorkflowActionParameters"]["WFItems"]
    empty=dictionary({})["WFWorkflowActionParameters"]["WFItems"]
    send=action("downloadurl",WFURL=variable_text(ref(replaced,"Updated Text")),
        WFHTTPMethod="POST",WFHTTPBodyType="File",WFHTTPHeaders=headers,
        WFFormValues=empty,WFRequestVariable=attachment(body,"If Result"))
    actions += [key,get_url,old,replaced,guard,send]
    if manual:
        parsed=action("detect.dictionary",WFInput=attachment(send,"Contents of URL"))
        received=getkey(parsed,"received");inserted=getkey(parsed,"inserted")
        actions += [parsed,received,inserted,
            summary("V2 server result",[("Received",received,"Dictionary Value"),
                ("Inserted",inserted,"Dictionary Value")], "Only counts displayed.")]
    actions += [action("conditional",GroupingIdentifier=guard_id,WFControlFlowMode=1),
                action("showresult",Text=token("V2 URL did not match the existing legacy route. No data sent.")),
                action("conditional",GroupingIdentifier=guard_id,WFControlFlowMode=2)]
    w["WFWorkflowActions"]=actions
    return w

if __name__=="__main__":
    p=argparse.ArgumentParser()
    p.add_argument("collector_const_id")
    p.add_argument("output",type=Path)
    p.add_argument("--manual",action="store_true")
    a=p.parse_args()
    a.output.write_bytes(plistlib.dumps(make(a.collector_const_id,a.manual)))
