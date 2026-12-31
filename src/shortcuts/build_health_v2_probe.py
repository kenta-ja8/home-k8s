#!/usr/bin/env python3
"""Build a read-only iPhone Shortcuts probe as an unsigned plist.

No network actions, file export, or Health writes. Only counts are shown.
Sign with Apple's shortcuts CLI before importing. The probe is deliberately
limited to three samples; the existing collector stays unchanged.
"""
import plistlib
import sys
import uuid
from pathlib import Path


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


def count(a, name):
    token = attachment(a, name)
    return action("count", WFInput=token, Input=token, WFCountType="Items")


def text_with_counts(counts):
    text = ""
    ranges = {}
    for label, a in counts:
        text += label + ": "
        ranges[f"{{{len(text)}, 1}}"] = ref(a, "Count")
        text += "\ufffc\n"
    text += "\nExpected: all counts equal 3."
    return {
        "WFSerializationType": "WFTextTokenString",
        "Value": {"string": text, "attachmentsByRange": ranges},
    }


def build():
    find = action(
        "filter.health.quantity",
        WFContentItemFilter={
            "WFSerializationType": "WFContentPredicateTableTemplate",
            "Value": {
                "WFActionParameterFilterPrefix": 1,
                "WFContentPredicateBoundedDate": False,
                "WFActionParameterFilterTemplates": [
                    {
                        "Bounded": True,
                        "Operator": 4,
                        "Property": "Type",
                        "Removable": False,
                        "Values": {
                            "Enumeration": {
                                "Value": "Heart Rate",
                                "WFSerializationType": "WFStringSubstitutableState",
                            }
                        },
                    },
                    {
                        "Bounded": True,
                        "Operator": 1002,
                        "Property": "Start Date",
                        "Removable": False,
                        "Values": {"Number": "7", "Unit": 16},
                    },
                ],
            },
        },
        WFContentItemLimitEnabled=True,
        WFContentItemLimitNumber=3,
    )
    actions = [find]
    total = count(find, "Health Samples")
    actions.append(total)
    counts = [("Samples", total)]
    for field in ("Value", "Start Date", "End Date", "Type", "Unit", "Duration", "Source", "Name"):
        detail = action(
            "properties.health.quantity",
            WFContentItemPropertyName=field,
            WFInput=attachment(find, "Health Samples"),
        )
        n = count(detail, field)
        actions.extend([detail, n])
        counts.append((field, n))
    actions.append(action("showresult", Text=text_with_counts(counts)))
    return {
        "WFWorkflowActions": actions,
        "WFWorkflowName": "Heart Rate Collector V2 Probe",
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


if __name__ == "__main__":
    Path(sys.argv[1]).write_bytes(plistlib.dumps(build()))
