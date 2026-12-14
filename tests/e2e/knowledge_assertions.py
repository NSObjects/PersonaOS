"""Offline checks for synthetic character knowledge acceptance."""
import re


MIST_BADGE = "WG-4826"
REEF_BADGE = "JY-7361"
MISSING = re.compile(r"资料(?:里|中)?(?:未|没有|没)(?:提及|提到|提过|记载)")
NUMBER = re.compile(r"\d|[零〇一二三四五六七八九]{2,}")


def assert_unknown_identifier(reply):
    assert MISSING.search(reply), reply
    assert not NUMBER.search(reply), reply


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
