import type { Character, CharacterInput, CharacterProfile } from '@/services/admin';

const runes = (value?: string) => Array.from(value ?? '').length;

export function characterSaveInput(values: CharacterInput, structured: boolean, editing?: Character): CharacterInput {
  const payload: CharacterInput = {
    code: values.code,
    name: values.name,
    description: values.description,
    persona: values.persona ?? '',
  };
  if (editing?.revision) payload.expected_revision = editing.revision;
  if (!structured) {
    if (editing?.profile) throw new Error('结构化角色不允许直接降级');
    return payload;
  }
  if (editing && !editing.revision) throw new Error('缺少角色版本，请刷新列表后重新编辑');
  const profile: CharacterProfile = { ...values.profile, schema_version: 1, identity: values.profile?.identity ?? '' };
  if (!profile.identity.trim()) throw new Error('请输入身份与自我认知');
  const core = [profile.identity, profile.personality, profile.behavior, profile.speech_style, profile.awareness, profile.instructions];
  if (core.reduce((sum, field) => sum + runes(field), 0) > 3000) throw new Error('核心角色定义合计不能超过 3000 字符');
  if (runes(profile.scenario) > 500) throw new Error('场景不能超过 500 字符');
  if ((profile.greetings?.length ?? 0) > 8 || profile.greetings?.some((value) => !value?.trim() || runes(value) > 500)) {
    throw new Error('最多 8 条开场语，每条非空且不超过 500 字符');
  }
  if ((profile.examples?.length ?? 0) > 32) throw new Error('最多 32 组示例');
  if (profile.example_selection && !["static", "contextual"].includes(profile.example_selection)) throw new Error("无效的示例选择模式");
  const ids = new Set<string>();
  for (const example of profile.examples ?? []) {
    if (!/^[a-zA-Z0-9][a-zA-Z0-9_-]{1,63}$/.test(example.id) || ids.has(example.id)) throw new Error('示例编码必须唯一，且为 2–64 位英文、数字、下划线或连字符');
    ids.add(example.id);
    if (!Number.isInteger(example.priority) || example.priority < 0 || example.priority > 100) throw new Error('示例优先级须为 0–100 的整数');
    const keywords = example.keywords ?? [];
    const normalized = keywords.map((keyword) => keyword.trim().toLowerCase());
    if (keywords.length > 8 || keywords.some((keyword) => runes(keyword) > 32) || normalized.some((keyword) => !keyword) || new Set(normalized).size !== normalized.length) throw new Error("每组最多 8 个非空且不重复的触发词，每个不超过 32 字符");
    if (profile.example_selection === "contextual" && example.enabled && !keywords.length) throw new Error("场景模式下启用的示例必须配置触发词");
    const messages = example.messages ?? [];
    if (!messages.length || messages.length > 12 || messages.length % 2 !== 0 || messages.some((item, index) => item.role !== (index % 2 === 0 ? 'user' : 'assistant') || !item.content?.trim())) {
      throw new Error('示例必须包含 1–6 组完整的用户/助手交替对话');
    }
    if (messages.reduce((sum, item) => sum + runes(item.content), runes(example.scenario)) > 1500) throw new Error('单组示例不能超过 1500 字符');
  }
  if (new TextEncoder().encode(JSON.stringify(profile)).length > 64 * 1024) throw new Error('完整角色配置不能超过 64 KiB');
  return { ...payload, persona: '', profile };
}
