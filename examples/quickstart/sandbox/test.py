from triage import route

cases = {
    "My invoice has two charges.": "billing",
    "I cannot sign in.": "access",
    "How do I reset my PASSWORD?": "access",
    "Where can I leave feedback?": "help",
}

for message, expected in cases.items():
    actual = route({"message": message})
    if actual != expected:
        raise AssertionError(f"{message!r} routed to {actual}, expected {expected}")

print(f"All {len(cases)} tickets routed correctly.")
