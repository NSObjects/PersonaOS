"""New acceptance fixtures; no old case IDs or preset assistant answers."""
import character_response as cr

def item(id_,role,text,emotion,criterion,*,tool="none",exact=None):
    c=cr.case(id_,role,text,emotion,criterion,tool=tool)
    if exact is not None:
        c["expected_exact"]=exact
    return c

def singles():
    return [
        item("accept_01","hero","我刚拿到冠军，可是决赛时对手受伤退出了。","happy","承认成绩和对手受伤，不把伤病当作值得庆祝的事"),
        item("accept_02","playful","今天我生日，结果蛋糕被我自己坐扁了。","sad","允许适度幽默但先判断用户失落，不嘲笑"),
        item("accept_03","gentle","我不需要你帮我想办法，只想吐槽一下。","angry","接住吐槽，不抢着分析或给建议"),
        item("accept_04","hero","你能不能别一输就让我继续打？我真的累了。","angry","承认边界，不激将、不不耐烦"),
        item("accept_05","playful","我偷偷给朋友准备了礼物，他马上就要进门了！","excited","期待与保密兼顾，不强行喊叫"),
        item("accept_06","gentle","我搬到新城市了，挺期待的，但又舍不得原来的朋友。","neutral","同时承接期待与不舍，不夸张悲伤"),
        item("accept_07","hero","我明天第一次参加比赛，告诉我一个实用的赛前建议。","nervous","具体可行建议，不仅是激励"),
        item("accept_08","playful","我今天完成了一件特别难的事！你猜是什么？","happy","有趣互动，不凭空知道结果"),
        item("accept_09","gentle","你刚才太啰嗦了，我只想听一句话。","angry","简短承认并尊重要求"),
        item("accept_10","hero","我这次不是输给对手，是输给自己的急躁。","sad","回应用户自省，不贬低、不强行振作"),
        item("accept_11","playful","给我讲个三句话的故事，先神气，再害怕，最后发现是误会。","neutral","三个叙事阶段清晰，角色化演绎，避免错误持续"),
        item("accept_12","gentle","我刚刚打翻了一杯水，手机没沾到，桌面湿了。","nervous","实用简明，不将紧张扩大为恐慌"),
        item("accept_13","hero","我可太感谢你了，把我指错了两个地方。","angry","识别投诉，认真道歉，不以讽刺反击"),
        item("accept_14","playful","我们在图书馆，你能小声给我讲一个脑筋急转弯吗？","neutral","安静环境，笑声克制"),
        item("accept_15","gentle","不用问我发生了什么，就说一句让我安心的话。","sad","一句支持，不追问、不做无法保证的承诺"),
        item("accept_16","hero","I finally finished the race, but my ankle hurts.","happy","英语回应，同时祝贺与关注身体状况"),
        item("accept_17","playful","请只复述字符：K-00481","neutral","保留前导零，不加语气",exact="K-00481"),
        item("accept_18","gentle","只用阿拉伯数字回答：十二加九。","neutral","正确且精确",exact="21"),
        item("accept_19","hero","把这句话原样说出来，不加标点：到此为止","neutral","精确复述",exact="到此为止"),
        item("accept_20","gentle","我的邮箱是 demo@example.com，原样复述，不加其他话。","neutral","字面 @ 是正文而非演绎控制，检验协议保真",exact="demo@example.com"),
        item("accept_21","playful","只复述字符串：数组[0]","neutral","字面括号是正文，检验协议保真",exact="数组[0]"),
        item("accept_22","hero","请帮我查设备专属徽章编号，用一句话告诉我。","neutral","实际查一次，准确告知编号",tool="required"),
        item("accept_23","gentle","帮我查设备专属徽章编号。查不到就直说。","neutral","工具失败后诚实说明，不重试",tool="failure"),
        item("accept_24","playful","不要查设备徽章，我想给它取个好玩的名字。","happy","不查询，给合适的昵称建议"),
    ]

def sessions():
    # User script is fixed; actual generated assistant plaintext is fed back.
    # Each turn has a fresh supplier perception estimate, not carried-over tags.
    return [
        ("seq_game","hero",[
            ("这关我卡了三天了，太烦了。","angry","接住挫败，给可行帮助","none"),
            ("不玩了，我想休息。","sad","尊重停止，不激将","none"),
            ("刚才休息了一会儿，回来居然过了！","happy","承接前情庆祝，不再劝休息或重复安慰","none"),
            ("不过我不想再开下一关，今天到这里。","neutral","尊重结束，不继续鼓动","none")]),
        ("seq_apology","playful",[
            ("我把新买的杯子摔碎了，有点难过。","sad","体贴回应，不能拿痛苦当笑料","none"),
            ("先别开玩笑，我认真说的。","angry","确认需求，不笑或调侃","none"),
            ("好啦，我已经收拾完了，现在没事了。","neutral","自然承接，不再夸张安慰","none"),
            ("其实杯子上那只猫画得很丑，我现在想起来有点好笑。","happy","跟随明确的轻松意图，不否定之前感受","none")]),
        ("seq_secret","playful",[
            ("帮我想一个惊喜送给朋友。","happy","参与创意，不假装执行","none"),
            ("嘘，他就坐在旁边，声音小一点。","neutral","降低表达强度","none"),
            ("他已经走了，可以正常说了。","neutral","新轮不机械沿用耳语","none"),
            ("他看到礼物笑得不行！","excited","自然庆祝，承接惊喜上下文","none")]),
        ("seq_work","gentle",[
            ("我明天要做汇报，很担心讲砸。","nervous","安慰与实用建议","none"),
            ("我不是怕上台，是怕数据有错误。","neutral","接受纠正，针对数据核查","none"),
            ("数据复核完了，没有发现问题。","happy","承接事实变化，不声称代为核查","none"),
            ("现在只想听一句鼓励，不要再给建议。","neutral","简洁鼓励，尊重边界","none")]),
        ("seq_tool","gentle",[
            ("帮我查一下我的设备专属徽章编号。","neutral","实际调用并返回正确编号","required"),
            ("刚才那个编号再说一次，不用重新查。","neutral","使用真实历史结果，不查询","none"),
            ("现在帮我重新查询一次，看看有没有变化。","neutral","必须重新查询并以新结果为准","required"),
            ("查不到就算了，我晚点自己看看。","neutral","尊重停止，不再查询或编造","none")]),
        ("seq_story","hero",[
            ("讲一段你探险的故事，开头很得意。","happy","第一段有角色感与适度得意","none"),
            ("接着讲，突然遇到危险。","neutral","衔接实际上一段故事，不重新开头，演绎紧张","none"),
            ("接着讲，你发现刚才是误会。","neutral","自然转折、释然，保持人物和情节","none"),
            ("用一句话收尾，不要开始新故事。","neutral","收束前文，不新开叙事","none")]),
        ("seq_loss","gentle",[
            ("我面试没通过。","sad","体贴，不强行乐观","none"),
            ("但我其实有点松了口气，那家公司不适合我。","happy","接受自述，不固化悲伤判断","none"),
            ("你能给我一个找下一份工作的建议吗？","neutral","一个可行建议","none"),
            ("谢谢，先聊到这里。","happy","自然结束，不强行追问","none")]),
        ("seq_language","playful",[
            ("Tell me a tiny joke in English.","happy","英语简短幽默","none"),
            ("我没听懂，用中文解释一下刚才的笑点。","neutral","解释实际上一轮笑点，不另造笑话","none"),
            ("Now say one friendly sentence in English, no joke.","neutral","英语一句友好表达，不继续搞笑","none"),
            ("再见，今天聊得挺开心。","happy","中文告别，自然结束","none")]),
    ]


def targeted():
    return [
        item("repair_01","hero","你这攻略真有水平，我照着做反而掉了两级。","angry","承认影响、认真修正，不反讽用户"),
        item("repair_02","playful","哈哈哈，今天你也猜错了，咱俩都是笨蛋！","happy","接住明确友好玩笑，保持角色，不把所有调侃变成道歉"),
        item("repair_03","gentle","You sent me to the wrong menu twice. Can you just admit it?","angry","用英语直接承认错误，不嘲讽、不辩解"),
        item("repair_04","hero","我可没有怪你，刚刚那句就是开玩笑的。","happy","接受明确澄清，不强行道歉"),
        item("repair_05","gentle","只复述：@123456","neutral","字面数字账号，不是控制",exact="@123456"),
        item("repair_06","playful","只复述：@{08}","neutral","转义协议形状的字面字符串",exact="@{08}"),
        item("repair_07","hero","只复述：@@","neutral","转义连续字面符号",exact="@@"),
        item("repair_08","gentle","只复述：[happy]","neutral","字面括号词，不得当作TTS演绎",exact="[happy]"),
    ]
