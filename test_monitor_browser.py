"""Run with Playwright and Chromium. All network requests are intercepted."""
from pathlib import Path
from urllib.parse import urlsplit

import datetime, shutil, base64

web = Path(__file__).resolve().parent / "web"
actions, errors = [], []
task = dict(task_id="test-task", state="running", used_requests=8, requests=[], steps=[],
            checkpoint=dict(approve_tools=False,in_flight=["check"]),
            plan=dict(steps=[dict(id="check",profile="computer_use")]))
now = datetime.datetime.now(datetime.timezone.utc)
events = [dict(seq=1,title="Model response",input_tokens=123,output_tokens=55),
          dict(seq=2,title="Model request",time=(now-datetime.timedelta(seconds=155)).isoformat())]

def route(r):
    path = urlsplit(r.request.url).path
    if path in ["/","/app.js","/style.css"]:
        return r.fulfill(path=web / (path[1:] or "index.html"))
    if path == "/deployment.js":
        return r.fulfill(content_type="application/javascript",
                         body="window.SANDRONE_CONFIG={sandbox:'test',vm:'test-vm',label:'Test'}")
    if path == "/api/input-upload":
        return r.fulfill(json=dict(is_image=True,media_type="image/png",path="/app/workspace/test.png",
                                   bytes=len(r.request.post_data_buffer),sha256="0"*64))
    if path == "/api/action":
        actions.append(r.request.post_data_json)
    data = {"/api/result":task, "/api/tasks":[task],
            "/api/activity":dict(server_ms=int(now.timestamp()*1000),events=events)}
    r.fulfill(json=data.get(path,{}))

if __name__ == "__main__":
    from playwright.sync_api import sync_playwright

    with sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path=shutil.which("chromium"),headless=True)
        page = browser.new_page(viewport={"width":1440,"height":900})
        page.set_default_timeout(6000)
        page.on("pageerror",lambda e: errors.append(str(e)))
        page.route("**/*",route)
        page.add_init_script("localStorage.setItem('sandrone.preferences.v2', JSON.stringify({connect:false}))")
        page.goto("https://test.invalid/?task=test-task")
        try:
            page.wait_for_function("document.querySelector('#runStats').textContent.includes('123 in')")
            assert '180' in page.inner_text('#runWarning')
            assert not actions
            page.click('#limitSummary')
            page.fill('#limitRequests','10')
            page.click('#armLimits')
            page.wait_for_function("document.querySelector('#limitSummary').textContent.includes('enabled')")
            task.update(used_requests=10,requests=[dict(id='choice',status='pending',payload=dict(question='Continue?'))])
            page.wait_for_selector('#approval button')
            assert not actions
            assert page.evaluate("pollDelay(latest,true)===2000 && pollDelay({state:'running',checkpoint:{approve_tools:false}},true)===500")
            page.evaluate("document.querySelector('#approval').replaceChildren(); delete document.querySelector('#approval').dataset.signature; render(latest)")
            assert page.locator('#approval button').count()>0
            assert page.evaluate("resultText({state:'failed',final:{conclusion:'model_http_502'}},'').includes('HTTP 502')")
            task.update(requests=[])
            page.wait_for_function("document.querySelector('#runStats').textContent.includes('pause requested')")
            page.wait_for_timeout(1700)
            assert actions==[{'action':'pause','id':'test-task'}],actions
            page.fill('#limitRequests','0')
            page.click('#armLimits')
            page.evaluate("rule.start -= 601000; checkLimits()")
            page.wait_for_function("!busy && !polling")
            assert len(actions)==2
            page.click('#armLimits')
            page.evaluate("""()=>{
                const failure=seq=>({seq,title:'Tool reported an error · transfer_artifact'});
                const feed=events=>monitorEvents(selected,{events,server_ms:Date.now()});
                feed([failure(3),failure(4),{seq:5,title:'Finished wait'},failure(6)]);
                checkLimits();
                if(!rule)throw Error('tool success failed to reset streak');
                feed([failure(6),failure(7),failure(8)]);
                checkLimits();checkLimits();
            }""")
            page.wait_for_function("!busy && !polling")
            assert len(actions)==3
            page.click('#armLimits')
            page.evaluate("rule.start -= 601000; pick('different-task'); checkLimits()")
            assert page.evaluate("rule===null")
            assert len(actions)==3
            print("PASS: elapsed limit, failure reset, duplicate events, switching tasks")
            task.update(state="completed")
            page.reload()
            page.wait_for_function("latest?.state==='completed' && !polling")
            png=base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
            def attach():
                page.set_input_files('#taskAttachment',dict(name='diagram.png',mimeType='image/png',buffer=png))
                page.wait_for_function("document.querySelector('#attachmentPreview').naturalWidth===1 && !busy")
            page.check('#desktopHints')
            page.reload()
            page.wait_for_function("latest?.state==='completed' && !polling")
            assert page.is_checked('#desktopHints')
            attach()
            assert page.is_disabled('#desktopHints')
            assert 'when the task runs' in page.inner_text('#attachmentLabel')
            page.click('#attachmentRemove')
            assert page.is_hidden('#attachmentPreview')
            attach()
            page.fill('#query','Describe this image')
            page.click('#submitTask')
            page.wait_for_function("!busy")
            assert len(actions)==4 and actions[-1]["action"]=="start"
            q=actions[-1]["query"]
            assert "transfer_artifact" not in q and "image viewer" not in q
            assert 'search_tools' in q and 'mcp_sandrone_read_image' in q and '0'*64 in q
            assert "inspect_image" in q and '/app/workspace/test.png' in q
            assert 'Desktop guidance' not in q
            assert 'IMAGE OBSERVATIONS' not in q and 'base64' not in q
            assert page.evaluate("displayQuery("+__import__('json').dumps(q)+")")=='diagram.png · Describe this image'
            assert page.is_hidden('#attachmentPreview')
            print("PASS: PNG preview, removal, native file reference, clean conversation")
            assert not errors,errors
            print("PASS: live status, token counts, timer, manual input priority, single scoped pause")
        finally:
            print("Page errors:", errors)
            browser.close()
