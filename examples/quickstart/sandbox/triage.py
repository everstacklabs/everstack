def route(ticket):
    """Pick a queue for an incoming support ticket."""
    text = ticket["message"].casefold()

    if "invoice" in text or "charge" in text:
        return "billing"
    if "sign in" in text or "password" in text:
        return "access"

    return "help"
