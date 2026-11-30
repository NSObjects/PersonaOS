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
    def test_diagnostics(self):
        allowed = p.allowed_tags("official_v5", cr.TAGS)
        self.assertEqual(p.diagnostics("[laughs][excited]好！[sad]可惜。", ["laughs","excited","sad"], allowed)["direction_switches"], 1)
        self.assertEqual(p.diagnostics("[happy][laughs][sad]好", ["happy","laughs","sad"], allowed)["adjacent_directions"], 1)
        self.assertTrue(p.diagnostics("[chuckles]哈哈好", ["chuckles"], allowed)["duplicate_laugh_candidate"])
        self.assertEqual(p.diagnostics("[unknown]", ["unknown"], allowed)["unsupported_tags"], ["unknown"])

if __name__ == "__main__":
    unittest.main()
