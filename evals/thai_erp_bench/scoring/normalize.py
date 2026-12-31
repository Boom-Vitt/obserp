"""Conservative normalization for the synthetic benchmark, not tax advice."""
import re
import unicodedata
from collections import Counter
from datetime import date
from decimal import Decimal, ROUND_HALF_UP


def text(value):
    if not isinstance(value, str):
        raise ValueError("expected text")
    return " ".join(unicodedata.normalize("NFC", value).translate(
        str.maketrans("๐๑๒๓๔๕๖๗๘๙", "0123456789")).casefold().split())


def money(value):
    """Keep exact decimals. Never round a candidate into a correct answer."""
    value = text(value)
    value = re.sub(r"^(?:thb\s*|฿\s*)|\s*(?:บาท|baht|thb)$", "", value).strip()
    if not re.fullmatch(r"[+-]?(?:[0-9]+|[0-9]{1,3}(?:,[0-9]{3})+)(?:\.[0-9]+)?", value):
        raise ValueError("invalid decimal string")
    return Decimal(value.replace(",", ""))


def vat(net):
    return format((money(net) * Decimal("0.07")).quantize(Decimal("0.01"), rounding=ROUND_HALF_UP), ".2f")


def canonical_date(value, era=None):
    value = text(value)
    for marker, label in (("พ.ศ.", "be"), ("ค.ศ.", "ce"), ("b.e.", "be"), ("a.d.", "ce")):
        if marker in value:
            if era is not None and era != label:
                raise ValueError("conflicting era")
            era = label
            value = value.replace(marker, "").strip()
    if re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}", value):
        year, month, day = map(int, value.split("-"))
    elif re.fullmatch(r"[0-9]{1,2}/[0-9]{1,2}/[0-9]{4}", value):
        day, month, year = map(int, value.split("/"))
    else:
        raise ValueError("unsupported date")
    if era == "be" or era is None and year >= 2400:
        year -= 543
    return date(year, month, day).isoformat()


def form_name(value):
    value = re.sub(r"[.\s]", "", text(value))
    match = re.fullmatch(r"(?:ภงด|pnd)(3|53)", value)
    if not match:
        raise ValueError("unsupported form")
    return "ภ.ง.ด." + match[1]


def char_f1(actual, expected):
    a, b = (Counter(re.sub(r"\s", "", text(v))) for v in (actual, expected))
    size = sum(a.values()) + sum(b.values())
    return Decimal(2 * sum((a & b).values())) / size if size else Decimal(1)


def exact(actual, expected, kind="text"):
    normalize = {"money": money, "date": canonical_date, "form": form_name, "text": text}[kind]
    try:
        return normalize(actual) == normalize(expected)
    except (ValueError, TypeError):
        return False
