"""A stand-in for a model on loopback: it asks for the tool named in WANT once,
then says it is done. It speaks as much of four APIs as the clients need."""
import json, os, sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
WANT='disks'; LOG=open(sys.argv[2],'a',buffering=1)
def log(**k): LOG.write(json.dumps(k)[:6000]+'\n')
def pick(names): 
    n=[x for x in names if x.endswith(WANT) and 'hearth' in x] or [x for x in names if x.endswith(WANT)]
    return n[0] if n else None
class H(BaseHTTPRequestHandler):
    protocol_version='HTTP/1.1'
    def log_message(self,*a): pass
    def out(self,body,ct='application/json'):
        b=body.encode() if isinstance(body,str) else json.dumps(body).encode()
        self.send_response(200); self.send_header('Content-Type',ct); self.send_header('Content-Length',str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_HEAD(self): self.out({})
    def do_GET(self):
        log(get=self.path)
        if self.path.startswith('/api/tags'): return self.out({'models':[{'name':'stand-in:latest','model':'stand-in:latest','modified_at':'2026-12-01T00:00:00.123456Z','size':1,'digest':'x','details':{'family':'llama','format':'gguf','parameter_size':'1B','quantization_level':'Q4'}}]})
        if self.path.startswith('/api/version'): return self.out({'version':'0.13.0'})
        self.out({'models':[],'data':[]})
    def do_POST(self):
        n=self.headers.get('Content-Length'); 
        if n is None:
            raw=b''
            while True:
                k=int(self.rfile.readline().strip() or b'0',16)
                if not k: self.rfile.readline(); break
                raw+=self.rfile.read(k); self.rfile.readline()
        else: raw=self.rfile.read(int(n))
        try: q=json.loads(raw or b'{}')
        except ValueError: q={}
        p=self.path.split('?')[0]
        sse=lambda ev:self.out(''.join((f'event: {e}\n' if e else '')+f'data: {json.dumps(d)}\n\n' for e,d in ev),'text/event-stream')
        if p.endswith('/messages'):
            names=[t.get('name','') for t in q.get('tools',[])]; res=[c for m in q['messages'] if isinstance(m['content'],list) for c in m['content'] if c.get('type')=='tool_result']
            t=pick(names); log(api='anthropic',all=len(names),hearth=[x for x in names if 'hearth' in x],result=res[-1:]); call=t and not res
            block={'type':'tool_use','id':'toolu_1','name':t,'input':{}} if call else {'type':'text','text':'DONE'}
            msg={'id':'msg_1','type':'message','role':'assistant','model':q.get('model'),'content':[],'stop_reason':None,'stop_sequence':None,'usage':{'input_tokens':1,'output_tokens':1}}
            stop='tool_use' if call else 'end_turn'
            if not q.get('stream'): return self.out({**msg,'content':[block],'stop_reason':stop})
            d={'type':'input_json_delta','partial_json':'{}'} if call else {'type':'text_delta','text':'DONE'}
            st=block if call else {'type':'text','text':''}
            return sse([(e['type'],e) for e in [{'type':'message_start','message':msg},{'type':'content_block_start','index':0,'content_block':st},{'type':'content_block_delta','index':0,'delta':d},{'type':'content_block_stop','index':0},{'type':'message_delta','delta':{'stop_reason':stop,'stop_sequence':None},'usage':{'output_tokens':1}},{'type':'message_stop'}]])
        if p.endswith('/responses'):
            tools=[]; 
            for t in q.get('tools',[]):
                if t.get('type')=='namespace': tools+=[(t['name'],x.get('name','')) for x in t.get('tools',[])]
                else: tools.append((None,t.get('name') or t.get('type','')))
            res=[i for i in q.get('input',[]) if i.get('type')=='function_call_output']
            hit=[(ns,x) for ns,x in tools if x.endswith(WANT) and 'hearth' in (ns or '')+x]
            log(api='openai',tools=[(ns or '')+'|'+x for ns,x in tools],result=res[-1:]); call=hit and not res
            if call: item={'type':'function_call','id':'fc_1','call_id':'call_1','name':hit[0][1],'arguments':'{}','status':'completed',**({'namespace':hit[0][0]} if hit[0][0] else {})}
            else: item={'type':'message','id':'m_1','role':'assistant','status':'completed','content':[{'type':'output_text','text':'DONE','annotations':[]}]}
            r={'id':'resp_1','object':'response','status':'completed','output':[item],'usage':{'input_tokens':1,'input_tokens_details':None,'output_tokens':1,'output_tokens_details':None,'total_tokens':2}}
            return sse([(e['type'],e) for e in [{'type':'response.created','response':{**r,'status':'in_progress','output':[]}},{'type':'response.output_item.added','output_index':0,'item':item},{'type':'response.output_item.done','output_index':0,'item':item},{'type':'response.completed','response':r}]])
        if 'enerateContent' in p:
            names=[f['name'] for t in q.get('tools',[]) for f in t.get('functionDeclarations',[])]; res=[x for c in q.get('contents',[]) for x in c.get('parts',[]) if 'functionResponse' in x]
            t=pick(names); log(api='gemini',path=p,hearth=[x for x in names if 'hearth' in x],result=res[-1:]); call=t and not res
            part={'functionCall':{'name':t,'args':{}}} if call else {'text':'DONE'}
            r={'candidates':[{'content':{'role':'model','parts':[part]},'finishReason':'STOP','index':0}],'usageMetadata':{'promptTokenCount':1,'candidatesTokenCount':1,'totalTokenCount':2}}
            return sse([(None,r)]) if 'stream' in p else self.out(r)
        if p=='/api/show': return self.out({'capabilities':['completion','tools'],'details':{'family':'llama'},'model_info':{},'template':'','parameters':'','modelfile':''})
        if p=='/api/chat':
            names=[t['function']['name'] for t in q.get('tools') or []]; res=[m for m in q['messages'] if m['role']=='tool']
            t=pick(names); log(api='ollama',tools=names,result=res[-1:]); call=t and not res
            m={'role':'assistant','content':'' if call else 'DONE',**({'tool_calls':[{'function':{'name':t,'arguments':{}}}]} if call else {})}
            h={'model':q['model'],'created_at':'2026-12-01T00:00:00.123456Z'}
            return self.out(json.dumps({**h,'message':m,'done':False})+'\n'+json.dumps({**h,'message':{'role':'assistant','content':''},'done':True,'done_reason':'stop','total_duration':1,'eval_count':1,'prompt_eval_count':1,'eval_duration':1,'prompt_eval_duration':1,'load_duration':1})+'\n','application/x-ndjson')
        log(post=p); self.out({})
ThreadingHTTPServer(('127.0.0.1',int(sys.argv[1])),H).serve_forever()
