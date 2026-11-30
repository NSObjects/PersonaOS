import unittest
import framed_speech_protocol as f
import speech_protocol_eval as x

class FramedTest(unittest.TestCase):
    def test_split(self):
        raw="@{08}你好，demo@example.com 数组[0] @@{08} @@@@ @{31}"
        expected,count=f.decode(raw)
        self.assertEqual(f.plain(expected),"你好，demo@example.com 数组[0] @{08} @@ ")
        self.assertEqual(count,2)
        for i in range(len(raw)+1):
            d=f.Decoder()
            tokens=d.feed(raw[:i])+d.feed(raw[i:],final=True)
            self.assertEqual(f.rendered(tokens),f.rendered(expected))
            self.assertEqual(f.plain(tokens),f.plain(expected))
        d=f.Decoder()
        tokens=[]
        for c in raw:
            tokens+=d.feed(c)
        tokens+=d.feed("",final=True)
        self.assertEqual(f.rendered(tokens),f.rendered(expected))
    def test_errors(self):
        for raw in ("@{99}你好","@{x}","@{08","@{08}","@{08}  @{31}","@{08}@{05}好","@{08}好@{00}再见"):
            with self.subTest(raw=raw),self.assertRaises(ValueError):
                f.decode(raw)
    def test_literals(self):
        for raw,expected in (("demo@example.com","demo@example.com"),("数组[0]","数组[0]"),("@@{08}","@{08}"),("@@@@","@@"),("[happy]","[happy]"),("@123456","@123456")):
            c=x.cr.case("x","gentle","repeat","neutral","exact")
            c["expected_exact"]=expected
            row=x.assess(raw,"B_framed",c,[],[])
            self.assertTrue(row["valid"],row)
            self.assertEqual(row["tags"],[])
    def test_first_ready(self):
        self.assertEqual(f.first_ready([(1,"@{"),(2,"08}"),(3," "), (4,"好")]),4)
        self.assertEqual(f.first_ready([(1,"@"),(2,"x")]),2)
        self.assertIsNone(f.first_ready([(1,"@{08}")]))
    def test_prompt(self):
        c=x.cr.cases()[0]
        prompt=x.prompt(c,"B_framed")
        for code in f.CODES:
            self.assertIn("@{"+code+"}",prompt)
        self.assertNotIn("标记为两位数字控制码",prompt)
        self.assertEqual({k[1:]:v for k,v in x.CODES.items()},f.CODES)

if __name__=="__main__":
    unittest.main()
