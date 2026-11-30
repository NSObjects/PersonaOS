import unittest
import character_response as cr
import official_speech_prompt as p

class PromptTest(unittest.TestCase):
    def test_arms(self):
        c = cr.cases()[0]
        for arm in p.ARMS:
            prompt = cr.instruction(c, arm)
            self.assertTrue(prompt.startswith(cr.instruction(c, "response_v2").split(cr.VOICE_GUIDE)[0].removesuffix("\\n")))
            self.assertNotIn(cr.VOICE_GUIDE, prompt)
            self.assertNotIn("[soft]", prompt)
            self.assertNotIn("[neutral]", prompt)
            self.assertNotIn("[fast]", prompt)
        self.assertEqual(len(p.allowed_tags("official_v4", cr.TAGS)), 13)
        self.assertEqual(len(p.allowed_tags("official_v5", cr.TAGS)), 36)
        self.assertEqual(len(p.allowed_tags("official_v6", cr.TAGS)), 36)
        self.assertTrue(cr.instruction(c, "official_v6").startswith(cr.instruction(c, "official_v5")))
        self.assertTrue(cr.instruction(c, "official_v6_1").startswith(cr.instruction(c, "official_v6")))
        self.assertEqual(p.allowed_tags("official_v6", cr.TAGS), p.allowed_tags("official_v6_1", cr.TAGS))
    def test_concise_arms(self):
        import re
        c = cr.cases()[0]
        old = p.guide("official_v6", cr.TAGS)
        short = p.guide("official_v6_2", cr.TAGS)
        examples = p.guide("official_v6_3", cr.TAGS)
        self.assertLess(len(short), len(old))
        self.assertTrue(examples.startswith(short))
        self.assertNotEqual(short, old)
        for arm in ("official_v6_2", "official_v6_3"):
            self.assertEqual(p.allowed_tags(arm, cr.TAGS), p.allowed_tags("official_v6", cr.TAGS))
            guide = p.guide(arm, cr.TAGS)
            self.assertEqual(set(re.findall(r"\[([^\[\]]+)\]", guide)), p.DIRECTIONS | p.EVENTS)
            self.assertEqual(cr.instruction(c, arm).split("\n【对话】")[1], guide.split("【对话】")[1])
    def test_diagnostics(self):
        allowed = p.allowed_tags("official_v5", cr.TAGS)
        self.assertEqual(p.diagnostics("[laughs][excited]好！[sad]可惜。", ["laughs","excited","sad"], allowed)["direction_switches"], 1)
        self.assertEqual(p.diagnostics("[happy][laughs][sad]好", ["happy","laughs","sad"], allowed)["adjacent_directions"], 1)
        self.assertTrue(p.diagnostics("[chuckles]哈哈好", ["chuckles"], allowed)["duplicate_laugh_candidate"])
        self.assertEqual(p.diagnostics("[unknown]", ["unknown"], allowed)["unsupported_tags"], ["unknown"])
        self.assertTrue(p.diagnostics("哈哈，太好了！[laughs]", ["laughs"], allowed)["any_laugh_overlap"])
        self.assertTrue(p.diagnostics("好。[excited][laughs]", ["excited","laughs"], allowed)["trailing_direction"])
        self.assertFalse(p.diagnostics("[excited]好！[laughs]", ["excited","laughs"], allowed)["trailing_direction"])

if __name__ == "__main__":
    unittest.main()
