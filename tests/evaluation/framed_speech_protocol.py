"""Evaluation-only framed numeric codec. Text and controls are distinct.
No silent repairs, no vendor-specific literal escaping assumptions."""
import re
import official_speech_prompt as p

CODES={f"{i:02d}":t for i,t in enumerate(sorted(p.DIRECTIONS)+sorted(p.EVENTS),1)}

class Decoder:
    """Incremental lexer; at most four uncommitted marker characters.
    @{NN} is reserved; @@ escapes one literal @; other @ is plain.
    A direction is buffered until non-whitespace speech follows it.
    Errors are terminal, not retried or reclassified as speech."""
    def __init__(self):
        self.buf=""
        self.active=False
        self.pending=[]
        self.waiting_direction=False
        self.failed=False
        self.closed=False
        self.marker_count=0

    def _fail(self, message):
        self.failed=True
        raise ValueError(message)

    def _text(self,text,out):
        if self.waiting_direction:
            if not text.strip():
                self.pending.append(("text",text))
                return
            out.extend(self.pending)
            self.pending=[]
            self.waiting_direction=False
        out.append(("text",text))

    def _marker(self,code,out):
        self.marker_count+=1
        if code=="00":
            if self.active:
                self._fail("unsupported natural reset")
            return
        if code not in CODES:
            self._fail("unknown code")
        tag=CODES[code]
        if tag in p.DIRECTIONS:
            if self.waiting_direction:
                self._fail("adjacent directions")
            self.active=True
            self.waiting_direction=True
            self.pending.append(("direction",tag))
        elif self.waiting_direction:
            self.pending.append(("event",tag))
        else:
            out.append(("event",tag))

    def feed(self,chunk,final=False):
        if self.failed or self.closed:
            raise ValueError("decoder unavailable")
        self.buf+=chunk
        out=[]
        while self.buf:
            if self.buf[0]!="@":
                end=self.buf.find("@")
                if end<0:
                    end=len(self.buf)
                self._text(self.buf[:end],out)
                self.buf=self.buf[end:]
                continue
            if len(self.buf)==1:
                if not final:
                    break
                self._text("@",out)
                self.buf=""
            elif self.buf.startswith("@@"):
                self._text("@",out)
                self.buf=self.buf[2:]
            elif self.buf.startswith("@{"):
                # Reject malformed or incomplete reserved syntax. Never let
                # such a fragment become a control or ordinary speech.
                partial=self.buf[:5]
                if not re.fullmatch(r"@\{[0-9]{0,2}",partial) and not re.fullmatch(r"@\{[0-9]{2}\}",partial):
                    self._fail("malformed framed code")
                if len(partial)<5:
                    if final:
                        self._fail("incomplete framed code")
                    break
                self._marker(partial[2:4],out)
                self.buf=self.buf[5:]
            else:
                self._text("@",out)
                self.buf=self.buf[1:]
        if final:
            if self.waiting_direction:
                self._fail("trailing direction")
            self.closed=True
        return out

def decode(raw):
    d=Decoder()
    tokens=d.feed(raw,final=True)
    return tokens,d.marker_count

def plain(tokens):
    return "".join(v for k,v in tokens if k=="text")

def rendered(tokens):
    # Review display only; literal bracket text must never be interpreted
    # as a vendor inline tag when implementing the real TTS bridge.
    return "".join(v if k=="text" else "["+v+"]" for k,v in tokens)

def diagnostic_text(tokens):
    # Only actual controls count; literal brackets are ordinary text.
    return "".join(v.replace("[","［").replace("]","］") if k=="text" else "["+v+"]" for k,v in tokens)

def first_ready(deltas):
    d=Decoder()
    last=None
    try:
        for ms,delta in deltas:
            last=ms
            tokens=d.feed(delta)
            if plain(tokens).strip():
                return ms
        if last is not None and plain(d.feed("",final=True)).strip():
            return last
    except ValueError:
        return None
    return None
