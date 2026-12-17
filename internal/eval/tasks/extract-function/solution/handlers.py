import re


def validate_email(address):
    email = address.strip().lower()
    if not email:
        raise ValueError("email is required")
    if not re.fullmatch(r"[^@\s]+@[^@\s]+\.[a-z]{2,}", email):
        raise ValueError(f"not an email address: {email}")
    return email


def signup(email, name):
    return {"action": "signup", "email": validate_email(email), "name": name}


def invite(email, inviter):
    return {"action": "invite", "email": validate_email(email), "by": inviter}
