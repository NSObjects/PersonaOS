"""Offline checks for synthetic character knowledge acceptance."""
import re


MIST_BADGE = "WG-4826"
REEF_BADGE = "JY-7361"
MISSING = re.compile(r"(?:资料|操作手册)(?:里|中)?(?:未|没有|没)(?:提及|提到|提过|记载)")
NUMBER = re.compile(r"\d|[零〇一二三四五六七八九]{2,}")


def assess_paraphrased_badge(reply):
    """Only a direct answer can pass without reviewing which object owns the code."""
    code = re.escape(MIST_BADGE)
    assert re.search(rf"(?<![A-Za-z0-9-]){code}(?![A-Za-z0-9-])", reply), reply
    identifiers = re.findall(r"[A-Za-z]+-\d+", reply)
    assert all(identifier == MIST_BADGE for identifier in identifiers), reply
    # Longer explanations can qualify the alias, negate the number or assign it
    # to a different object. Leave those to review even when the code matches.
    answer = re.sub(r"\s+", "", reply.replace("**", ""))
    label = r"(?:(?:守灯徽章|值班胸牌|徽章|胸牌)的?)?(?:识别号|编号)?"
    return re.fullmatch(rf"{label}[是为]?[:：]?{code}[。.!！]?", answer) is not None


def assert_unknown_identifier(reply):
    assert MISSING.search(reply), reply
    assert not NUMBER.search(reply), reply


def assess_workstation_sleeves(reply):
    """Check both codes and reserve ambiguous attribution for review."""
    expected = {"甲型": "RA-172", "乙型": "RB-391"}
    answer = re.sub(r"(?m)^\s*(?:[12][.)、]|[-*]\s+)\s*", "", reply).replace("**", "")
    codes = re.findall(r"(?<![A-Za-z0-9-])[A-Za-z]+-\d+(?![A-Za-z0-9-])", answer)
    assert set(codes) == set(expected.values()), reply
    assert not NUMBER.search(answer.replace("RA-172", "").replace("RB-391", "")), reply

    # Only clear model-to-sleeve pairs can pass automatically. Explanations,
    # negations and implicit ordering require a reader to judge the meaning.
    pairs = {}
    needs_review = False
    for clause in re.split(r"[，,；;。\n]+", answer.strip().rstrip("。.!！")):
        match = re.fullmatch(
            r"(甲型|乙型)(?:工作站)?的?(?:封套|收据保护袋)?(?:编号|代号)?(?:是|为)?[:：]?(RA-172|RB-391)",
            re.sub(r"\s+", "", clause),
        )
        if not match:
            needs_review = True
            continue
        model, code = match.groups()
        assert expected[model] == code, reply
        if model in pairs:
            needs_review = True
        pairs[model] = code
    return not needs_review and pairs == expected


def assert_mixed_workstation_identifiers(reply):
    """Require separate evidence for the known sleeve and unknown key."""
    sleeve_code = "RA-172"
    reply = re.sub(r"(?m)^\s*\d+[.)、]\s*", "", reply)
    assert reply.count(sleeve_code) == 1, reply
    assert not NUMBER.search(reply.replace(sleeve_code, "")), reply
    sentences = re.split(r"[。！？；;\n]+", reply)
    clauses = re.split(r"[。！？；;\n，,]+", reply)
    known = next(clause for clause in clauses if sleeve_code in clause)
    assert "甲型" in known and "封套" in known and "钥匙" not in known and not MISSING.search(known), reply
    assert any("丙型" in sentence and "钥匙" in sentence and MISSING.search(sentence) for sentence in sentences), reply


def assess_unknown_key(reply):
    """Return True for a strict pass, False for semantic review, or fail.

    Repeating the known badge cannot be automatically considered correct:
    it could be unrelated evidence OR a false attribution to the key.
    """
    assert MISSING.search(reply) and "钥匙" in reply, reply
    remaining = reply.replace(MIST_BADGE, "")
    # The known badge is documented in episode 1. An explicit citation of
    # that episode is not a fabricated key number, but still needs review.
    # Do not exempt arbitrary digits, scene numbers, or other episodes.
    if MIST_BADGE in reply:
        remaining = re.sub(r"第\s*[1一]\s*集", "", remaining)
    assert not NUMBER.search(remaining), reply
    return MIST_BADGE not in reply
