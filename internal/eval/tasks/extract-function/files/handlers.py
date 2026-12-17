import re


def signup(email, name):
    email = email.strip().lower()
    if not email:
        raise ValueError("email is required")
    if not re.fullmatch(r"[^@\s]+@[^@\s]+\.[a-z]{2,}", email):
        raise ValueError(f"not an email address: {email}")
    return {"action": "signup", "email": email, "name": name}


def invite(email, inviter):
    email = email.strip().lower()
    if not email:
        raise ValueError("email is required")
    if not re.fullmatch(r"[^@\s]+@[^@\s]+\.[a-z]{2,}", email):
        raise ValueError(f"not an email address: {email}")
    return {"action": "invite", "email": email, "by": inviter}
