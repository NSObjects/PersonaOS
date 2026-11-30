import json
import unittest
from unittest.mock import patch
import speech_acceptance_eval as a

class AcceptanceTest(unittest.TestCase):
    def test_fixtures(self):
        singles=a.fixtures.singles()
        sessions=a.fixtures.sessions()
        self.assertEqual(len(singles),24)
        self.assertEqual(len(sessions),8)
        self.assertEqual(sum(len(ts) for _,_,ts in sessions),32)
        self.assertEqual(len({c["id"] for c in singles}),24)
        self.assertTrue(all(not c["history"] for c in singles))
    def test_review(self):
        evidence={k:"具体证据" for k in a.DIMENSIONS}
        row=dict(id="one",evidence=evidence,**{k:4 for k in a.DIMENSIONS})
        self.assertEqual(a.parse_reviews(json.dumps({"reviews":[row]}),["one"])["one"],row)
        with self.assertRaises(ValueError):
            a.parse_reviews(json.dumps({"reviews":[row,row]}),["one"])
        with self.assertRaises(ValueError):
            a.parse_reviews(json.dumps({"reviews":[dict(row,acting=True)]}),["one"])
    def test_rollout(self):
        result=[]
        def fake(key,model,c,arm):
            return dict(case=c,plain="generated-"+c["id"],error=None,parse_error=None)
        with patch.object(a.protocol,"evaluate",side_effect=fake):
            a.rollout("key","model","seq","hero",[("u1","neutral","c1","none"),("u2","neutral","c2","none")],result.append)
        self.assertEqual(result[1]["case"]["history"],[{"role":"user","content":"u1"},{"role":"assistant","content":"generated-seq_1"}])
    def test_stop(self):
        rows=[]
        with patch.object(a.protocol,"evaluate",return_value=dict(plain="",error=None,parse_error="invalid")):
            a.rollout("key","model","seq","hero",[("u1","neutral","c1","none"),("u2","neutral","c2","none")],rows.append)
        self.assertEqual(len(rows),1)

if __name__=="__main__":
    unittest.main()
