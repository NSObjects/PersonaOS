import unittest
import speech_protocol_eval as x

class ProtocolTest(unittest.TestCase):
    def test_equivalent(self):
        target="[whispering]嘘。[surprised]是你！[laughs]"
        codes=x.REVERSE["whispering"]+"嘘。"+x.REVERSE["surprised"]+"是你！"+x.REVERSE["laughs"]
        raw='{"segments":[{"style":"whispering","events":[],"text":"嘘。"},{"style":"surprised","events":[],"text":"是你！"},{"style":"continue","events":["laughs"],"text":""}]}'
        self.assertEqual(x.inline_parse(target),target)
        self.assertEqual(x.codes_parse(codes),target)
        self.assertEqual(x.schema_parse(raw),target)
    def test_invalid(self):
        for raw, parser in [("[softly]好",x.inline_parse),("@99好",x.codes_parse),
            (x.REVERSE["happy"]+"好@00好了",x.codes_parse),
            ('{"segments":[{"style":"happy","events":[],"text":"好"},{"style":"natural","events":[],"text":"好了"}]}',x.schema_parse),
            ('{"segments":[{"style":"softly","events":[],"text":"好"}]}',x.schema_parse),
            ('{"segments":[{"style":"natural","style":"natural","events":[],"text":"好"}]}',x.schema_parse)]:
            with self.assertRaises(ValueError):
                parser(raw)
    def test_guide(self):
        c = x.cr.cases()[0]
        for arm in ("B_clean","B_guide","A_guide"):
            prompt = x.prompt(c,arm)
            for tag in x.TAGS:
                token = x.REVERSE[tag] if arm.startswith("B") else "["+tag+"]"
                self.assertIn(token+" ",prompt)
            self.assertNotIn("仅允许下列原样英文标签",prompt)
            self.assertEqual(x.wire_arm(arm),"B_codes" if arm.startswith("B") else "A_inline")
        self.assertIn(x.DETAIL["tired"],x.prompt(c,"B_guide"))
        self.assertNotIn(x.DETAIL["tired"],x.prompt(c,"B_clean"))
    def test_timing(self):
        self.assertEqual(x.first_ready([(1,"[hap"),(2,"py]"),(3,"好")],"A_inline"),3)
        self.assertEqual(x.first_ready([(1,"@"),(2,x.REVERSE["happy"][1:]),(3,"好")],"B_codes"),3)
        self.assertEqual(x.first_ready([(1,'{"segments":[{"style":"natural","events":[],"text":"好"'),(2,"}"),(3,"]}")],"C_schema"),2)

if __name__=="__main__":
    unittest.main()
