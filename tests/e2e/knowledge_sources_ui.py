"""Chromium source management acceptance with MySQL, Redis Search and Ark."""

import hashlib
import os

from playwright.sync_api import expect

from capability_draft_ui import BASE, api_create, api_get, create_device, csrf_headers


def upload(page, button, name, text):
    content = text.encode("utf-8")
    with page.expect_file_chooser() as selection:
        button.click()
    selection.value.set_files({"name": name, "mimeType": "text/plain", "buffer": content})
    return hashlib.sha256(content).hexdigest()[:12]


def put(request, endpoint, data):
    response = request.put(BASE + endpoint, headers=csrf_headers(request), data=data)
    assert response.ok, (endpoint, response.status, response.text())
    return response.json()["data"]


def confirm(page, row, action):
    row.get_by_role("button", name=action).click()
    page.locator(".ant-popconfirm:visible button.ant-btn-primary").click()


def verify_knowledge_sources(page, request):
    key = os.environ["PERSONAOS_EMBEDDING_API_KEY"]
    assert key, "knowledge source acceptance requires an Ark embedding key"
    response = request.patch(
        BASE + "/api/system/provider-configs/volcengine",
        headers=csrf_headers(request),
        data={"ark_api_key": key},
    )
    assert response.ok, f"could not configure Ark embeddings: HTTP {response.status}"

    name, code = "浏览器来源验收", "browser_sources"
    page.goto(BASE + "/capability-resources", wait_until="domcontentloaded")
    page.get_by_role("button", name="新增资源").click(timeout=30000)
    editor = page.get_by_role("dialog", name="新增能力资源")
    editor.get_by_role("combobox").first.click()
    page.locator(".ant-select-dropdown:visible").get_by_text("知识库", exact=True).click()
    editor.get_by_label("唯一编码").fill(code)
    editor.get_by_label("资源名称").fill(name)
    first_hash = upload(page, editor.get_by_role("button", name="选择知识文档"),
                        "station-a.txt", "甲型仪表需每日检查。\n")
    editor.locator("button.ant-btn-primary").last.click()
    expect(editor).not_to_be_visible(timeout=30000)
    resource_row = page.get_by_role("row").filter(has_text=code)
    expect(resource_row).to_be_visible()
    resources = api_get(request, "/api/capability-resources?kind=knowledge_base")
    resource = next(item for item in resources if item["code"] == code)
    source_path = f"/api/capability-resources/{resource['id']}/knowledge-sources"

    role = api_create(request, "/api/characters", {
        "code": code, "name": name, "persona": "负责维护测试仪表。",
    })
    device = create_device(request, "BROWSER_SOURCES", role["id"], False)
    device_path = f"/api/device-types/{device['id']}"
    put(request, device_path + "/capability-draft", {
        "voice_id": 0, "tool_ids": [], "skill_ids": [], "knowledge_base_ids": [resource["id"]],
    })
    active_path = device_path + "/active-config"
    initial = put(request, active_path, {})
    assert initial["knowledge_bases"][0]["reference"] == resource["reference"], initial

    resource_row.get_by_role("button", name="知识来源").click()
    sources = page.get_by_role("dialog", name=f"知识来源 · {name}")
    first = sources.get_by_role("row").filter(has_text="station-a.txt")
    expect(first).to_contain_text(first_hash)
    expect(first.get_by_role("button", name="移除")).to_be_disabled()
    expect(sources.get_by_text(f"当前版本：{resource['reference']}", exact=True)).to_be_visible()
    baseline = api_get(request, source_path)

    second_hash = upload(page, sources.get_by_role("button", name="增量导入"),
                         "station-b.txt", "乙型仪表的编号是 B-483。\n")
    second = sources.get_by_role("row").filter(has_text="station-b.txt")
    expect(second).to_contain_text(second_hash, timeout=30000)
    appended = api_get(request, source_path)
    assert appended["version"] != baseline["version"], appended
    assert baseline["sources"][0] in appended["sources"], appended

    replacement_hash = upload(page, second.get_by_role("button", name="更新"),
                              "station-b.txt", "乙型仪表的编号改为 B-507。\n")
    expect(second).to_contain_text(replacement_hash, timeout=30000)
    updated = api_get(request, source_path)
    assert updated["version"] != appended["version"], updated
    assert baseline["sources"][0] in updated["sources"], updated
    expect(sources.get_by_text(f"当前版本：{updated['version']}", exact=True)).to_be_visible()

    current = api_get(request, active_path)
    assert current["knowledge_bases"][0]["reference"] == baseline["version"], current
    reapplied = put(request, active_path, {})
    assert reapplied["knowledge_bases"][0]["reference"] == updated["version"], reapplied
    updated_second = next(item for item in updated["sources"] if item["name"] == "station-b.txt")
    reindex_url = BASE + source_path + f"/{updated_second['source_id']}/reindex"
    with page.expect_response(reindex_url, timeout=30000) as reindex:
        confirm(page, second, "重建")
    assert reindex.value.ok, reindex.value.status
    reindexed_version = reindex.value.json()["data"]["reference"]
    expect(sources.get_by_text(f"当前版本：{reindexed_version}", exact=True)).to_be_visible(timeout=30000)
    expect(second).to_contain_text(replacement_hash)
    rebuilt = api_get(request, source_path)
    rebuilt_second = next(item for item in rebuilt["sources"] if item["name"] == "station-b.txt")
    assert rebuilt["version"] != updated["version"], rebuilt
    assert rebuilt_second["source_id"] == updated_second["source_id"], rebuilt_second
    assert rebuilt_second["revision"] != updated_second["revision"], rebuilt_second
    assert rebuilt_second["content_sha256"] == updated_second["content_sha256"], rebuilt_second
    assert rebuilt["version"] == reindexed_version, rebuilt

    confirm(page, second, "移除")
    expect(first.get_by_role("button", name="移除")).to_be_disabled(timeout=30000)
    expect(second).to_have_count(0)
    removed = api_get(request, source_path)
    assert removed["version"] != rebuilt["version"], removed
    assert removed["sources"] == baseline["sources"], removed
    assert api_get(request, active_path)["knowledge_bases"][0]["reference"] == updated["version"]

    sources.locator("button.ant-modal-close").click()
    expect(sources).not_to_be_visible()
    print("PASS Chromium knowledge sources: upload, append, replace, rebuild, remove and published version isolation",
          flush=True)
