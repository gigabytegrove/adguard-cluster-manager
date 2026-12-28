#!/usr/bin/env python3
"""Run on the isolated, reserved AGCM systemd lab only; no production hosts."""
import http.cookiejar
import json
import os
from pathlib import Path
import ssl
import subprocess
import time
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parent
PASSWORD = "correct-horse-battery"
TLS = ssl._create_unverified_context()  # isolated disposable lab only
R = ["--root-hints", "/lab/root.hints", "--trust-anchor", "/lab/root.ds", "--no-blocklist"]

def run(*args, input=None, timeout=180, check=True):
    r = subprocess.run(args, input=input, text=True, capture_output=True, timeout=timeout)
    if check and r.returncode:
        # Never emit command arguments or output containing enrollment credentials.
        raise RuntimeError(f"{args[0]} failed (rc={r.returncode})")
    return r

def ex(n, *args, **kw):
    return run("docker", "exec", "-i", f"n{n}", *args, **kw)

def write(n, path, value):
    ex(n, "sh", "-c", f"umask 077; cat > {path}", input=value+"\n")

def wait(fn, label, seconds=120):
    end = time.monotonic()+seconds
    last = None
    while time.monotonic()<end:
        try:
            if (v:=fn()):
                return v
        except Exception as exc:
            last = exc
        time.sleep(1)
    raise AssertionError(f"Timeout: {label}; {last}")

class API:
    def __init__(self, n, login=True):
        self.n=n
        self.csrf=""
        self.opener=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPSHandler(context=TLS),urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        if login:
            self.csrf=self.call("POST","/auth/login",{"user":"admin","password":PASSWORD})["csrf"]
    def call(self, method, path, body=None, headers=None):
        h={"Content-Type":"application/json","X-CSRF-Token":self.csrf,**(headers or {})}
        req=urllib.request.Request(f"https://10.77.0.1{self.n}:8443/api/v1{path}", data=None if body is None else json.dumps(body).encode(), headers=h,method=method)
        with self.opener.open(req, timeout=120) as res:
            return json.load(res)
    def nodes(self):
        return {n["name"]:n for n in self.call("GET","/nodes")}
    def token(self, policy="default", new=""):
        return self.call("POST","/enroll-tokens",{"policyId":policy,"newPolicyName":new,"minutes":60})["token"]

def node(n):
    run("bash",str(ROOT/"lab/lab.sh"),"node",str(n),timeout=300)
    run("bash",str(ROOT/"lab/lab.sh"),"install",str(n),timeout=300)
    wait(lambda:ex(n,"agcm","setup-state",check=False).stdout.strip()=="needed",f"n{n} setup")
def setup(n,*args):
    r=ex(n,"agcm","setup","--unattended","--node-name",f"n{n}",*args,*R,timeout=1600)
    assert "Setup finished" in r.stdout, f"n{n} setup did not finish"
    assert ex(n,"agcm","setup-state").stdout.strip()=="member"
def join(n,token,adopt=None):
    write(n,"/lab/token",token)
    args=["--join-file","/lab/token"]
    if adopt:
        write(n,"/lab/agh-pw",adopt["secretValue"])
        args+=["--adopt","--adguard-user",adopt["user"],"--adguard-password-file","/lab/agh-pw","--accept-cluster-settings"]
    setup(n,*args)
    ex(n,"rm","-f","/lab/token","/lab/agh-pw")
def credentials(api,n):
    return api.call("POST",f"/nodes/{api.nodes()[f'n{n}']['id']}/adguard-credentials",{})["result"]
def rewrite(api,policy,answer):
    h={"X-AGCM-Policy":policy}
    current=api.call("GET","/config",headers=h)["sections"]["rewrites"]
    api.call("POST","/config",{"base":{"rewrites":current["revision"]},"changes":{"rewrites":{"enabled":True,"items":[{"domain":"policy-test.lan","answer":answer,"enabled":True}]}},"message":"Isolated qualification"},h)
def dns(addr,tcp=False):
    args=["docker","exec","infra","dig","+short","+time=2","+tries=1"]
    if tcp: args.append("+tcp")
    return run(*args,"@"+addr,"policy-test.lan","A",check=False).stdout.strip()
def ca(n):
    return ex(n,"openssl","x509","-in","/etc/adguard-cluster-manager/ca.pem","-noout","-fingerprint","-sha256").stdout.strip()
def cluster(api):
    return api.call("GET","/cluster")["cluster"]["id"]
def vip(api,policy,ip,vrid,numbers):
    ids=api.nodes()
    api.call("PUT","/vips/new",{"name":policy+"-vip","policyId":policy,"address":ip+"/24","vrid":vrid,"members":[{"node":ids[f"n{i}"]["id"],"interface":"eth0","priority":0} for i in numbers],"preempt":False,"preemptDelay":0,"unicast":True,"advertMs":1000,"checkSeconds":1,"rise":2,"fall":2,"enabled":True},{"X-AGCM-Policy":policy})
def owners(ip):
    return [i for i in range(1,6) if (ip+"/24") in ex(i,"ip","-4","-o","addr","show","dev","eth0").stdout]

def main():
    # Only the release wrapper may create this reserved lab and verify names.
    if os.environ.get("AGCM_ENROLLMENT_LAB")!="disposable":
        raise RuntimeError("Run through the disposable release qualification wrapper.")
    run("bash",str(ROOT/"lab/lab.sh"),"infra",timeout=900)
    for i in range(1,7): node(i)
    # An EOF and a contradictory invocation must not create any identity.
    r=ex(6,"agcm","setup",input="",check=False,timeout=60)
    assert r.returncode!=0 and ex(6,"agcm","setup-state").stdout.strip()=="needed"
    r=ex(6,"agcm","setup","--create","--join","not-a-token",check=False)
    assert r.returncode!=0 and ex(6,"agcm","setup-state").stdout.strip()=="needed"
    print("PASS: EOF and conflicting options never create a cluster",flush=True)
    setup(1,"--create","--cluster-name","Parent","--admin-password-file","/lab/pw")
    parent=API(1)
    for i in (2,3):join(i,parent.token())
    parent_id=cluster(parent)
    wait(lambda:len(parent.nodes())==3 and all(n["online"] for n in parent.nodes().values()),"parent three-member inventory")
    rewrite(parent,"default","192.0.2.41")
    wait(lambda:all(dns(f"10.77.0.1{i}")=="192.0.2.41" for i in (1,2,3)),"parent DNS")
    setup(4,"--create","--cluster-name","KidSafe source","--admin-password-file","/lab/pw")
    source=API(4);join(5,source.token())
    source_id=cluster(source)
    assert source_id!=parent_id and ca(4)!=ca(1)
    rewrite(source,"default","192.0.2.42")
    wait(lambda:all(dns(f"10.77.0.1{i}")=="192.0.2.42" for i in (4,5)),"source DNS")
    # Authenticated preview changes must invalidate the final request. No provisioning.
    token=parent.token(new="KidSafe")
    local=API(6,False)
    headers={"X-Setup-Code":ex(6,"agcm","setup-code").stdout.strip()}
    q={"mode":"join","agh":"fresh","token":token}
    preview=local.call("POST","/setup/join-preview",q,headers)
    assert preview["clusterId"]==parent_id and preview["policyName"]=="KidSafe" and preview["policyId"]
    local.call("POST","/setup/run",{**q,"joinReview":"invalid-review"},headers)
    wait(lambda:(lambda st:st.get("error") and not st["busy"])(local.call("GET","/setup/status")),"stale review rejected")
    assert ex(6,"agcm","setup-state").stdout.strip()=="needed"
    print("PASS: stale reviewed destination rejected before identity creation",flush=True)
    # Retire the replica through the source cluster and adopt its DNS into a new policy.
    cred5=credentials(source,5)
    wait(lambda:source.nodes()["n5"]["online"] and not source.nodes()["n5"]["leader"],"source replica")
    source.call("DELETE",f"/nodes/{source.nodes()['n5']['id']}")
    wait(lambda:ex(5,"agcm","setup-state",check=False).stdout.strip()=="needed","source replica detached")
    join(5,token,cred5)
    kid=wait(lambda:next((p for p in parent.call("GET","/policies")["policies"] if p["name"]=="KidSafe"),None),"KidSafe policy")
    assert kid["id"]==preview["policyId"]
    cred4=credentials(source,4)
    token2=parent.token(policy=kid["id"])
    mp=wait(lambda:source.call("POST","/migration/preview",{"token":token2}),"singleton migration")
    assert mp["sourceId"]==source_id and mp["destination"]["policyId"]==kid["id"]
    result=source.call("POST","/migration/prepare",{"token":token2,"sourceId":source_id,"review":mp["destination"]["review"],"passphrase":"qualification-backup-passphrase"})
    assert result["backup"] and result["original"]
    wait(lambda:ex(4,"agcm","setup-state",check=False).stdout.strip()=="needed","retired singleton")
    assert ex(4,"agcm","setup","--unattended","--create","--admin-password-file","/lab/pw",check=False).returncode!=0
    join(4,token2,cred4)
    wait(lambda:len(parent.nodes())==5 and all(n["online"] for n in parent.nodes().values()),"five destination members")
    assert {parent.nodes()[f"n{i}"].get("policyId") or "default" for i in (1,2,3)}=={"default"}
    assert {parent.nodes()[f"n{i}"].get("policyId") for i in (4,5)}=={kid["id"]}
    assert all(ca(i)==ca(1) for i in range(1,6))
    assert all(cluster(API(i))==parent_id for i in range(1,6))
    rewrite(parent,kid["id"],"192.0.2.42")
    wait(lambda:all(dns(f"10.77.0.1{i}",tcp)==("192.0.2.41" if i<=3 else "192.0.2.42") for i in range(1,6) for tcp in (False,True)),"policy-isolated DNS over UDP and TCP")
    vip(parent,"default","10.77.0.101",51,(1,2,3))
    vip(parent,kid["id"],"10.77.0.102",52,(4,5))
    wait(lambda:len(owners("10.77.0.101"))==1 and owners("10.77.0.101")[0] in (1,2,3) and len(owners("10.77.0.102"))==1 and owners("10.77.0.102")[0] in (4,5) and all(dns(ip,tcp)==value for ip,value in (("10.77.0.101","192.0.2.41"),("10.77.0.102","192.0.2.42")) for tcp in (False,True)),"policy-isolated VIP ownership and DNS",180)
    for i in (4,5):
        ex(i,"systemctl","restart","adguard-cluster-manager")
        wait(lambda:ex(i,"agcm","setup-state",check=False).stdout.strip()=="member",f"restart n{i}")
        assert ca(i)==ca(1) and cluster(API(i))==parent_id
    print("PASS: 3 parent + 2 migrated KidSafe nodes, one cluster and CA, exact policies, UDP/TCP DNS and VIP isolation, restart",flush=True)

if __name__=="__main__":
    main()
