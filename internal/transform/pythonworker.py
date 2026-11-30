import sys,json,builtins,contextlib,io,os,traceback,decimal,linecache,tokenize
requests=os.fdopen(3,'r',encoding='utf-8')
answers=os.fdopen(4,'w',encoding='utf-8')
def watch_parent():
    # A worker busy in a script does not see its request pipe close when the
    # exporter is gone, and an exporter that was killed stops nobody. So a
    # thread looks once a second whether the worker's parent is still the
    # process that started it, and ends the worker when it is not: an orphan
    # is given another parent. It is started here, before the memory limit
    # and the sandbox, with what it calls bound now, so neither a limit too
    # small for a thread nor a script that replaces os.getppid stops it, and
    # the launcher goes on only once the thread runs: a thread still starting
    # when the limit is installed could fail of it before its first line.
    # Its stack is small, since it counts against that limit, and its
    # modules are imported in here, so the launcher's own names stay as they
    # were.
    import _thread,time
    parent,getppid,leave,sleep=os.getppid(),os.getppid,os._exit,time.sleep
    running=_thread.allocate_lock()
    running.acquire()
    def watch():
        running.release()
        while True:
            # A script that has used all of limits.max_script_memory leaves
            # none for the number getppid answers with. The watch outlives
            # that, and whatever else is raised in here, and looks again a
            # second later: it must not end while the worker lives. Nothing
            # is named after except, so nothing a script can replace.
            try:
                sleep(1)
                if getppid()!=parent: leave(0)
            except: pass
    try: _thread.stack_size(262144)
    except Exception: pass
    try:
        _thread.start_new_thread(watch,())
        running.acquire(True,5)
    except Exception: pass
    try: _thread.stack_size(0)
    except Exception: pass
watch_parent()
del watch_parent
for _module in json.loads(sys.argv[1]) or []:
    try: __import__(_module)
    except Exception: pass
max_memory=int(sys.argv[2]) if len(sys.argv)>2 else 0
# What every run fails with under a limit the interpreter alone is past,
# None under any other.
no_room=None
if max_memory>0:
    # limits.max_script_memory: the worker's whole address space, the
    # interpreter and its preloaded libraries included, set after they have
    # loaded so a limit too small for them fails a run, not the start.
    #
    # An interpreter already holds more than a small limit when it gets
    # here, one built with its library inside it some 40 MiB where a
    # distribution's holds 20: under such a limit nothing more can be
    # allocated, and a script that only called metric() failed with a
    # MemoryError that named the limit and not the reason, or the worker
    # did not start at all, as it happened to go. So the limit is not set
    # then, and every run fails saying what the interpreter holds and what
    # to set (where /proc says what it holds, which is where the limit is
    # enforced).
    held=0
    try:
        with open('/proc/self/status') as status:
            for line in status:
                if line.startswith('VmSize:'): held=int(line.split()[1])*1024
    except Exception: pass
    if held>=max_memory:
        no_room='MemoryError: limits.max_script_memory (%d bytes) is less than the %d bytes this Python interpreter holds before a script runs, so no script can run under it; set at least %dMiB, or 0 for no limit'%(max_memory,held,(held+(1<<20)-1>>20)+16)
    else:
        import resource
        resource.setrlimit(resource.RLIMIT_AS,(max_memory,max_memory))
    del held
# zoneinfo reads its search path through sysconfig, which imports threading
# from Python 3.12 on. threading is blocked, so a script's import zoneinfo
# would fail; it is imported here, before the sandbox, and sysconfig's
# reference to threading is dropped below once the sandbox is in place.
try: import zoneinfo
except Exception: pass
def value_helpers():
    # The value-parsing helpers a script calls as parse_bytes(text) and the
    # rest: the jq functions of the same names (internal/expr/values.go),
    # which must give the same number, and the same error, for every input;
    # both are tested against testdata/values/helpers.json. Each number is
    # read exactly, as a fraction of whole numbers, and divided once at the
    # end, which Python rounds to the nearest float as Go's big.Rat does.
    # Patterns are matched whole (fullmatch), with ASCII classes alone, and
    # only ASCII letters are lowered, so no other letter, such as the Kelvin
    # sign, folds into a unit.
    import re
    num=r'([0-9]+(?:\.[0-9]*)?|\.[0-9]+)'
    bytes_syntax=re.compile(num+r'[ \t]*([A-Za-z]*)')
    units={'':1,'b':1}
    for i,letter in enumerate('kmgtpe'):
        units[letter+'ib']=1024**(i+1); units[letter+'b']=1000**(i+1); units[letter]=1024**(i+1)
    go_units='(ns|us|\u00b5s|\u03bcs|ms|s|m|h|d)'
    go_syntax=re.compile(r'[+-]?(?:'+num+go_units+r')+')
    go_part=re.compile(num+go_units)
    go_seconds={'ns':(1,10**9),'us':(1,10**6),'\u00b5s':(1,10**6),'\u03bcs':(1,10**6),'ms':(1,1000),'s':(1,1),'m':(60,1),'h':(3600,1),'d':(86400,1)}
    clock_syntax=re.compile(r'((?:[0-9]+[-.])?[0-9]+(?::[0-9]+){1,2})(\.[0-9]+)?')
    iso_syntax=re.compile(r'P(?:'+num+r'W)?(?:'+num+r'D)?(?:T(?:'+num+r'H)?(?:'+num+r'M)?(?:'+num+r'S)?)?')
    iso_years_months=re.compile(r'P[^T]*[YM]')
    rfc3339=re.compile(r'([0-9]{4})-([0-9]{2})-([0-9]{2})[Tt ]([0-9]{2}):([0-9]{2}):([0-9]{2})(?:\.([0-9]+))?([Zz]|[+-][0-9]{2}(?::?[0-9]{2})?)?')
    http_date=re.compile(r'([A-Za-z]{3}), ([0-9]{1,2}) ([A-Za-z]{3}) ([0-9]{4}) ([0-9]{2}):([0-9]{2}):([0-9]{2}) ([A-Za-z]{3}|[+-][0-9]{4})')
    percent_syntax=re.compile(r'([+-]?)'+num+r'[ \t]*%')
    quantity_syntax=re.compile(r'([+-]?)'+num+r'(Ki|Mi|Gi|Ti|Pi|Ei|[numkMGTPE]|[eE][+-]?[0-9]{1,2})?')
    quantity_suffixes={'':(1,1),'n':(1,10**9),'u':(1,10**6),'m':(1,1000),'k':(10**3,1),'M':(10**6,1),'G':(10**9,1),'T':(10**12,1),'P':(10**15,1),'E':(10**18,1),
                       'Ki':(1024,1),'Mi':(1024**2,1),'Gi':(1024**3,1),'Ti':(1024**4,1),'Pi':(1024**5,1),'Ei':(1024**6,1)}
    weekdays=['sun','mon','tue','wed','thu','fri','sat']
    months=['jan','feb','mar','apr','may','jun','jul','aug','sep','oct','nov','dec']
    bytes_hint='write a number, then optionally blanks and a unit: B, KiB to EiB, kB to EB, or K to E'
    duration_hint='write it as Go does (1h2m3.5s, 2d4h), as a clock (01:02:03, 1-02:03:04) or in ISO 8601 (PT1H2M3S)'
    time_hint='write it in RFC 3339 (2026-10-03T09:00:00Z) or as an HTTP date (Sat, 03 Oct 2026 09:00:00 GMT)'
    percent_hint='write a number followed by %, such as 55.12%'
    quantity_hint='write a number and a Kubernetes suffix or none: Ki to Ei, n, u, m, k, M to E, or an exponent such as e3'
    digits_hint='a number in it has more than 100 digits'
    lower=str.maketrans('ABCDEFGHIJKLMNOPQRSTUVWXYZ','abcdefghijklmnopqrstuvwxyz')
    escapes={'"':'\\"','\\':'\\\\','\a':'\\a','\b':'\\b','\f':'\\f','\n':'\\n','\r':'\\r','\t':'\\t','\v':'\\v'}
    def quoted(text):
        # The text as Go's strconv.Quote writes it, as the jq helper's
        # error quotes it (model.Quoted): past 64 bytes of UTF-8 cut to its
        # first 64, at a character boundary, with its length after.
        whole=text.encode('utf-8','surrogatepass')
        head=text
        if len(whole)>64:
            cut=64
            while cut>0 and (whole[cut]&0xC0)==0x80: cut-=1
            head=whole[:cut].decode('utf-8','surrogatepass')
        out=[]
        for c in head:
            if c in escapes: out.append(escapes[c])
            elif c<' ' or c=='\x7f': out.append('\\x%02x'%ord(c))
            elif not c.isprintable(): out.append('\\u%04x'%ord(c) if ord(c)<0x10000 else '\\U%08x'%ord(c))
            else: out.append(c)
        q='"'+''.join(out)+'"'
        return q if len(whole)<=64 else q+'... (%d bytes)'%len(whole)
    def unreadable(helper,text,what,why):
        return ValueError('%s cannot read %s as %s: %s'%(helper,quoted(text),what,why))
    def kind(v):
        if v is None: return 'None'
        if isinstance(v,bool): return 'a bool'
        if isinstance(v,(int,float)): return 'a number'
        return 'a '+type(v).__name__
    def text_of(helper,v,numbers):
        # A str, or, where numbers is set, a number as already being bytes
        # or seconds, given back as it is; anything else is a TypeError
        # saying what the helper reads.
        if isinstance(v,str): return str(v)
        if numbers and isinstance(v,(int,float)) and not isinstance(v,bool): return None
        raise TypeError('%s reads text%s, not %s'%(helper,' or a number' if numbers else '',kind(v)))
    def decimal(digits):
        # A number num matched, as a fraction (n, d); None past 100 digits.
        whole,_,fraction=digits.partition('.')
        if len(whole)+len(fraction)>100: return None
        return int('0'+whole+fraction),10**len(fraction)
    def trim(text): return text.strip(' \t\r\n')
    def parse_bytes(value):
        text=text_of('parse_bytes',value,True)
        if text is None: return value
        m=bytes_syntax.fullmatch(trim(text))
        unit=m and units.get(m.group(2).translate(lower))
        if unit is None: raise unreadable('parse_bytes',text,'a size',bytes_hint)
        n=decimal(m.group(1))
        if n is None: raise unreadable('parse_bytes',text,'a size',digits_hint)
        return n[0]*unit/n[1]
    def parse_duration(value):
        text=text_of('parse_duration',value,True)
        if text is None: return value
        s=trim(text)
        total=[0,1]
        def add(digits,un,ud):
            n=decimal(digits)
            if n is None: raise unreadable('parse_duration',text,'a duration',digits_hint)
            total[0]=total[0]*n[1]*ud+n[0]*un*total[1]; total[1]*=n[1]*ud
        bad=lambda: unreadable('parse_duration',text,'a duration',duration_hint)
        if s in ('0','+0','-0'): return 0.0
        if go_syntax.fullmatch(s):
            for m in go_part.finditer(s): add(m.group(1),*go_seconds[m.group(2)])
            if s[0]=='-': total[0]=-total[0]
            return total[0]/total[1]
        m=clock_syntax.fullmatch(s)
        if m:
            fields,fraction=m.group(1).split(':'),m.group(2) or ''
            first=fields[0]
            if '-' in first or '.' in first:
                days,_,hours=first.partition('-' if '-' in first else '.')
                if len(fields)!=3 or len(hours)!=2 or hours>'23': raise bad()
                fields=[days,hours]+fields[1:]
            seconds=[86400,3600,60,1][4-len(fields):]
            for i,field in enumerate(fields):
                if i>0 and (len(field)!=2 or (seconds[i]<3600 and field>'59')): raise bad()
                if i==len(fields)-1: field+=fraction
                add(field,seconds[i],1)
            return total[0]/total[1]
        if iso_years_months.match(s): raise unreadable('parse_duration',text,'a duration','years and months have no fixed length in seconds')
        m=iso_syntax.fullmatch(s)
        if m and s!='P' and not s.endswith('T'):
            parts=list(zip(m.groups(),[7*86400,86400,3600,60,1]))
            last=max(i for i,(n,_) in enumerate(parts) if n is not None)
            for i,(n,unit) in enumerate(parts):
                if n is None: continue
                # Only the last part may have a fraction, as ISO 8601 has it.
                if i!=last and '.' in n: raise bad()
                add(n,unit,1)
            return total[0]/total[1]
        raise bad()
    def civil_seconds(year,month,day,hour,minute,second):
        # Unix seconds of a date and a time in UTC, None for one that does
        # not exist; the days counted as in Howard Hinnant's days_from_civil,
        # as the jq helper counts them.
        if not 1<=month<=12 or day<1 or hour>23 or minute>59 or second>59: return None
        month_days=[31,28,31,30,31,30,31,31,30,31,30,31][month-1]
        if month==2 and year%4==0 and (year%100!=0 or year%400==0): month_days=29
        if day>month_days: return None
        y=year-1 if month<=2 else year
        era=y//400; yoe=y-era*400; mp=(month+9)%12
        doy=(153*mp+2)//5+day-1
        doe=yoe*365+yoe//4-yoe//100+doy
        return (era*146097+doe-719468)*86400+hour*3600+minute*60+second
    def zone_offset(zone):
        if zone in ('Z','z'): return 0
        digits=zone[1:].replace(':','')
        hours=int(digits[:2]); minutes=int(digits[2:]) if len(digits)==4 else 0
        if hours>23 or minutes>59: return None
        return -(hours*3600+minutes*60) if zone[0]=='-' else hours*3600+minutes*60
    def parse_time(value):
        text=text_of('parse_time',value,False)
        s=trim(text)
        bad=lambda why=time_hint: unreadable('parse_time',text,'a time',why)
        m=rfc3339.fullmatch(s)
        if m:
            g=m.groups()
            if g[7] is None: raise bad('it names no zone or offset, so it is no single moment; add Z or an offset')
            offset=zone_offset(g[7])
            seconds=civil_seconds(*[int(x) for x in g[:6]])
            if offset is None or seconds is None: raise bad()
            if g[6] is None: return float(seconds-offset)
            n=decimal('.'+g[6])
            if n is None: raise bad(digits_hint)
            return ((seconds-offset)*n[1]+n[0])/n[1]
        m=http_date.fullmatch(s)
        if m:
            g=m.groups()
            month=months.index(g[2].translate(lower)) if g[2].translate(lower) in months else -1
            zone=g[7].translate(lower)
            if zone in ('gmt','utc'): offset=0
            elif zone[0] in '+-': offset=zone_offset(zone)
            else: offset=None
            if offset is None: raise bad()
            seconds=civil_seconds(int(g[3]),month+1,int(g[1]),int(g[4]),int(g[5]),int(g[6]))
            weekday=weekdays.index(g[0].translate(lower)) if g[0].translate(lower) in weekdays else -1
            if month<0 or weekday<0 or seconds is None: raise bad()
            if weekday!=(seconds//86400+4)%7: raise bad('the weekday is not that of the date')
            return float(seconds-offset)
        raise bad()
    def parse_percent(value):
        # A ratio, 55.12% is 0.5512: Prometheus's base unit for a ratio.
        text=text_of('parse_percent',value,False)
        m=percent_syntax.fullmatch(trim(text))
        if not m: raise unreadable('parse_percent',text,'a percentage',percent_hint)
        n=decimal(m.group(2))
        if n is None: raise unreadable('parse_percent',text,'a percentage',digits_hint)
        return (-n[0] if m.group(1)=='-' else n[0])/(n[1]*100)
    def parse_quantity(value):
        # A Kubernetes quantity in its base unit, cores or bytes: 100m is
        # 0.1, 2Gi 2147483648; the suffix in its case, no blank inside.
        text=text_of('parse_quantity',value,True)
        if text is None: return value
        m=quantity_syntax.fullmatch(trim(text))
        if not m: raise unreadable('parse_quantity',text,'a quantity',quantity_hint)
        n=decimal(m.group(2))
        if n is None: raise unreadable('parse_quantity',text,'a quantity',digits_hint)
        suffix=m.group(3) or ''
        if suffix in quantity_suffixes: un,ud=quantity_suffixes[suffix]
        else:
            e=int(suffix[1:])
            un,ud=(10**e,1) if e>=0 else (1,10**-e)
        return (-n[0] if m.group(1)=='-' else n[0])*un/(n[1]*ud)
    return parse_bytes,parse_duration,parse_time,parse_percent,parse_quantity
parse_bytes,parse_duration,parse_time,parse_percent,parse_quantity=value_helpers()
del value_helpers
blocked={'socket','_socket','ssl','_ssl','subprocess','_posixsubprocess','ctypes','_ctypes','multiprocessing','_multiprocessing','threading','mmap','pty','pathlib','shutil','tempfile'}
script_blocked={'importlib','posix','nt','_io','_thread','select','selectors','fcntl','termios'}
import _io
real_import=builtins.__import__
def guarded_import(name,globals=None,*a,**kw):
    top=name.split('.')[0]
    if top in blocked or name in {'urllib.request','urllib.error','urllib.robotparser'}: raise ImportError('module disabled by exporter')
    if top in script_blocked and (globals or {}).get('__name__')=='__collector__': raise ImportError('module disabled by exporter')
    return real_import(name,globals,*a,**kw)
builtins.__import__=guarded_import
for _name in [n for n in sys.modules if n.split('.')[0] in blocked or n in {'posix','nt'}]: del sys.modules[_name]
# sysconfig needs threading only for the lock it made when it loaded; left
# as its attribute, the blocked module would be one attribute away.
if 'threading' in vars(sys.modules.get('sysconfig',sys)): del sys.modules['sysconfig'].threading
def denied(*a,**kw): raise RuntimeError('operation disabled by exporter')
for _name in ('system','popen','spawnl','spawnle','spawnlp','spawnlpe','spawnv','spawnve','spawnvp','spawnvpe','posix_spawn','posix_spawnp','execl','execle','execlp','execlpe','execv','execve','execvp','execvpe','fork','forkpty','openpty','pipe','pipe2','open','listdir','scandir','walk','fwalk','remove','unlink','rename','replace','mkdir','makedirs','rmdir','removedirs','link','symlink','truncate','ftruncate','chmod','chown','lchown','mkfifo','mknod','fdopen','read','readv','pread','write','writev','pwrite','sendfile','dup','dup2','close','closerange','kill','killpg'):
    if hasattr(os,_name): setattr(os,_name,denied)
def tz_roots():
    # Time zone data may be read, and nothing else: the system's (zoneinfo's
    # TZPATH, where dateutil.tz looks too), dateutil's bundled copy and the
    # tzdata package's, when they are there. Resolved now, before the
    # sandbox, so a symlink out of them leads nowhere.
    roots=['/usr/share/zoneinfo','/usr/lib/zoneinfo','/usr/share/lib/zoneinfo','/etc/zoneinfo']
    try:
        import zoneinfo
        roots+=list(zoneinfo.TZPATH)
    except Exception: pass
    for package in ('dateutil.zoneinfo','tzdata'):
        try: roots.append(os.path.dirname(__import__(package,fromlist=['_']).__file__))
        except Exception: pass
    return tuple(sorted({os.path.realpath(r).rstrip(os.sep)+os.sep for r in roots if r}))
tz_readable_roots=tz_roots()
tz_readable_files={os.path.realpath('/etc/localtime')}
def tz_readable(file,mode):
    if mode not in ('r','rb','rt','br','tr') or not isinstance(file,(str,bytes,os.PathLike)): return False
    try:
        path=os.fsdecode(os.fspath(file))
        real=os.path.realpath(path)
    except Exception: return False
    return real in tz_readable_files or real.startswith(tz_readable_roots)
def tz_only(real):
    # open(), io.open() and io.FileIO read time zone data and nothing else.
    def opened(file,mode='r',*a,**kw):
        if tz_readable(file,mode): return real(file,mode,*a,**kw)
        raise RuntimeError('operation disabled by exporter')
    return opened
def code_only(open_code):
    # The importer reads a module's source and bytecode through _io.open.
    def opened(file,mode='r',*a,**kw):
        if mode=='rb' and isinstance(file,str) and file.endswith(('.py','.pyc')): return open_code(file,mode,*a,**kw)
        if tz_readable(file,mode): return open_code(file,mode,*a,**kw)
        raise RuntimeError('operation disabled by exporter')
    return opened
# A traceback shows a library frame's source line, which linecache reads
# through tokenize.open, and tokenize opens it with its _builtin_open: the
# real open where tokenize was imported before the sandbox, as it is above
# (Python 3.13 imports it only when linecache first reads a file, which is
# after the sandbox, and that read was refused). So a script reached any
# file through tokenize.open or linecache.getline; they read a module's
# source, as the importer does, and time zone data, and nothing else.
tokenize._builtin_open=code_only(io.open)
builtins.open=tz_only(io.open); io.FileIO=tz_only(_io.FileIO); _io.open=code_only(_io.open); io.open=builtins.open; _io.FileIO=io.FileIO
del _io, _name, code_only, tz_only, tz_roots
class Response:
    # The body is sent once: text is the same string. timings, tls, url,
    # redirects, http_version and remote_ip are jq's $timings, $tls, $url,
    # $redirects, $http_version and $remote_ip, or None.
    def __init__(self,x):
        self.status_code=x['status_code']; self.headers=x['headers']; self.body=self.text=x['body']
        self.timings=x.get('timings'); self.tls=x.get('tls'); self.url=x.get('url'); self.redirects=x.get('redirects')
        self.http_version=x.get('http_version'); self.remote_ip=x.get('remote_ip')
    @property
    def ok(self):
        # Whether the status is a success: an HTTP 2xx, or a grpc call's 0;
        # None where there is no status to say.
        s=self.status_code
        return None if s is None else s==0 or 200<=s<300
    def header(self,name,default=None):
        # One header's values joined by ", ", as jq's $headers has them, the
        # name in any case; default when the response has none.
        values=[v for k,vs in (self.headers or {}).items() if k.lower()==name.lower() for v in vs]
        return ', '.join(values) if values else default
    def json(self): return json.loads(self.text)
    def yaml(self):
        try:
            import yaml
        except ImportError: raise RuntimeError('yaml library is not available')
        return yaml.safe_load(self.text)
def label_text(name,v):
    # A label value as text, the way jq labels are written (transform/labeltext.go):
    # numbers as JSON writes them, booleans as true and false, None as no label.
    if v is None or isinstance(v,str): return v
    if isinstance(v,bool): return 'true' if v else 'false'
    if isinstance(v,int): return str(v)
    if isinstance(v,float):
        if v!=v: return 'NaN'
        if v in (float('inf'),float('-inf')): return '+Inf' if v>0 else '-Inf'
        if v==0: return '0'
        if 1e-6<=abs(v)<1e21:
            text=format(decimal.Decimal(repr(v)),'f')
            return text.rstrip('0').rstrip('.') if '.' in text else text
        return repr(v)
    if isinstance(v,(dict,list,tuple,set)): raise ValueError('label %r is a %s, not a single value; pass one value, or join them with ",".join(...)'%(name,type(v).__name__))
    # Bytes are the text they hold, not Python's way of writing them.
    if isinstance(v,(bytes,bytearray)): return bytes(v).decode('utf-8','replace')
    # Whatever else it is, as it writes itself; what holds so many of its
    # own kind, one inside another, that the interpreter cannot write it is
    # no single value either.
    try: return str(v)
    except RecursionError: pass
    raise ValueError('label %r is a %s nested too deep to be written, not a single value; pass one value'%(name,type(v).__name__))
def shown(v):
    # A value as an error names it: as Python writes it, but a list, a
    # dict, a tuple or a set as what it is and how many items it has, as
    # the exporter names one (model.ShowValue). Written out, one nested
    # deeper than the interpreter follows it ended the error that was to
    # name it with a RecursionError, and one of a thousand items made an
    # error of a thousand items.
    if isinstance(v,(dict,list,tuple,set,frozenset)): return 'a %s of %d item%s'%(type(v).__name__,len(v),'' if len(v)==1 else 's')
    try: return repr(v)
    except RecursionError: return 'a %s nested too deep to be written'%type(v).__name__
def wire(v):
    # A string is written as long as it is at least, each time it is met:
    # its length is added to what the answer's strings come to (whole[2]).
    if type(v) is str: whole[2]+=len(v); return v
    # NaN and the infinities have no JSON form: each goes as a marker the
    # exporter reads back as the float (transform/python.go).
    if isinstance(v,float) and (v!=v or v in (float('inf'),float('-inf'))):
        return '\x00pue-nonfinite:'+('NaN' if v!=v else '+Inf' if v>0 else '-Inf')+'\x00'
    if isinstance(v,(dict,list,tuple)):
        # A list or a dict gone through before is in the answer more than
        # once, or holds itself: the answer is then weighed, once (weigh),
        # before any more of it is copied. Nothing is called for one met
        # the first time, and what is called for one met again may not
        # have a frame left where this walk still has: it is then asked
        # of the next. The copy of a dict is kept (made), in the order the
        # copies are finished, for the look at their keys once the answer
        # is copied (answer): they are dicts and nothing else whatever
        # they are copies of, and say what is written, where a look at
        # what the script left would have to ask it.
        i=id(v)
        if i not in met: met.add(i)
        elif whole[1] is None:
            try: again()
            except RecursionError: pass
        if isinstance(v,dict): v={k:wire(x) for k,x in v.items()}; made.append(v); return v
        return [wire(x) for x in v]
    return v
def metric_number(name,what,v):
    # A value or timestamp as a number: a bool as 1 or 0, a numeric string
    # as the number it reads as, a number of another kind that says what
    # float it is (a Decimal, a Fraction, a numpy number) as that float, and
    # anything else refused naming the metric. A whole number too large for
    # a float is refused the same way, not with the interpreter's
    # OverflowError, which names neither the metric nor what to do.
    if isinstance(v,bool): return 1.0 if v else 0.0
    if isinstance(v,(int,float)):
        try: return float(v)
        except OverflowError: pass
        raise ValueError('metric %r %s is a whole number of %d digits, too large for a float, which every sample is'%(name,what,len(str(abs(v)))))
    if isinstance(v,str):
        try: return float(v.strip())
        except ValueError: pass
    elif not isinstance(v,(bytes,bytearray)) and hasattr(type(v),'__float__'):
        try: return float(v)
        except (TypeError,ValueError,OverflowError): pass
    raise ValueError('metric %r %s %s is not a number'%(name,what,shown(v)))
def script_error(e):
    # The error as a traceback of the script's own frames, innermost last:
    # the worker's frames (this launcher, run as "<string>") are dropped, and
    # of the rest the five innermost are kept, the failing line among them.
    # Chained exceptions ("During handling of ...") are trimmed alike. It is
    # handed on in the pieces the traceback module makes it of, the lines of
    # a frame or of an exception each, for what writes it to join (failed).
    shown=traceback.TracebackException.from_exception(e)
    te,seen=shown,set()
    while te is not None and id(te) not in seen:
        seen.add(id(te))
        te.stack=traceback.StackSummary.from_list([f for f in te.stack if f.filename!='<string>'][-5:])
        te=te.__cause__ or te.__context__
    return shown.format()
deepest,most=int(sys.argv[3]),int(sys.argv[4])
def too_deep(): return RecursionError('data is nested more than %d deep, or a list or a dict in it holds itself; the exporter reads what a script leaves in data nested %d deep at most, as deep as it decodes a response'%(deepest,deepest))
def too_long(what): return OverflowError('what the script left in %s is longer than limits.max_output_bytes (%d bytes) written out, a list or a dict that is there more than once being written each time; leave less there, or raise limits.max_output_bytes'%(what,most))
# A script can leave one list or dict in an answer many times over, or in
# itself. Python keeps it once, and JSON writes it out each time it is met:
# a list that holds another twice, which holds a third twice, forty of them,
# is forty lists to the script and a million million values written, and
# one that holds itself has no end. A walk that does not remember where it
# has been goes through all of that. So a walk that meets a list or a dict
# it has met (wire), or whose count of values grows (plain) or has passed
# what fits the bytes the exporter takes, limits.max_output_bytes (plain),
# has the answer weighed before it goes on. weigh goes through each list and
# dict one time, however often it is there, in a loop, remembering the ones
# it is inside of: it finds one that holds itself when it comes back to it,
# and adds up what the rest is written as without writing it, in the time
# and the memory the script took to build it. An answer that holds nothing
# twice is not bounded here: it is as long as what the script built, and is
# written as it always was, for the exporter to measure.
#
# A string is another matter. One long string that is in an answer many
# times, as the items of a list, the values of a dict or a label of every
# metric, is in a list or a dict that is there once, and is written each
# time: a hundred thousand characters held five thousand times are five
# hundred million written, which the worker made in its memory, a gigabyte
# and seconds of it, for the exporter to read the first of, refuse and stop
# the worker over. So the walks that go through an answer anyway add up how
# long its strings are, each as often as it is met, which is how often it
# is written (plain, wire; whole[2]): a string is written as long as it is
# at least, whatever its characters are escaped as, so an answer whose
# strings come to more than limits.max_output_bytes is longer than the
# exporter takes, and is refused unwritten (answer), as one that holds a
# list too often is. The sum is of strings of exactly that type.
#
# A key is written as often as its dict is, as long as it is at least, and
# one string can be the key of every dict of an answer: a hundred thousand
# characters as the one key of five thousand rows, or as the name of a
# label of five thousand metrics, are five hundred million written too.
# But no walk goes through the keys, and to add them up for every dict, as
# the strings are, cost half again of what looking through an answer costs
# (sixty percent of the look through five thousand metrics, a fifth of
# writing them), for keys that are a few characters each in nearly every
# answer there is. So the keys of a few dicts are added up, and those
# dicts stand for the ones around them. Of each level of a plain answer
# that has four values or more, and a level below it, the fourth value and
# every sixty-first after it are looked at, and the keys of those that are
# dicts are taken as often as the level has values for each one looked at
# (plain): four times in a level of four, sixty-four times in one of
# sixty-four, and near sixty-one times in a long one. Of the dicts the
# copy of any other answer is made of, in the order the copy finished
# them, a dict after the dicts inside it, the fourth and every sixty-first
# after it are looked at, and their keys taken as often as the copy has
# dicts for each one looked at (answer). Only where the look found keys,
# and the keys taken so and the strings together are more than
# limits.max_output_bytes, or within sixty-four characters of it, which
# stand for the keys of the levels of fewer than four values, the answer's
# own among them, are the keys of the answer added up, those of every
# dict, each as often as it is written (keyed), and the answer is refused
# when the keys and the strings together are longer than the limit, as for
# the strings alone. What writes an answer nested too deep for wire passes
# every key, and adds each. A key counts when it is a string, of that type
# or of a class made of it, as long as it is; a number, a boolean or None
# is written in a few characters, and counts nothing. So an answer is
# refused only when it is longer than the limit for certain, and the same
# answer ends the same way each time: which dicts are looked at goes by
# where they stand in the answer and by nothing else. One whose long keys
# are in dicts the look does not pass, or in so few of a level's dicts
# that those looked at do not come to the limit when they stand for the
# rest, may be written, and refused by the exporter, as before: the look
# does not pass the first three values of a level, a level of fewer than
# four values, or the first three dicts of a copy. And so is one that is
# longer than the limit only with its numbers and its punctuation.
#
# The look costs an ordinary answer two to five hundredths of its
# look-through, a level kept and the keys of a few dicts joined, and of the
# copy of one that is no JSON as it is, whose dicts are kept for it, no
# more. It cost more where the dict looked at was unlike the rest, while
# each one looked at was taken for sixty-one wherever it stood and the keys
# were added up in a walk of their own: one dict of fifty thousand keys as
# the fourth value of four, or one key of twenty thousand characters in
# the fourth of five thousand rows, had all the keys of the answer added
# up, at twice the look again, every scrape, for an answer well within the
# limit. Taken for the four values of its level the one dict costs the
# joining of its own keys, a sixth of the look, and nothing else. And
# where all the keys are added up for an answer that is then within the
# limit, they are added up from the levels the look kept, which costs what
# adding them up for every answer would: half again of the look through
# rows, three quarters of the look through metrics, a quarter of writing
# either.
class Unwritable(Exception): pass
whole=[None,None,0]
met=set()
made=[]
joined=''.join
def key_size(d):
    # How long the keys of d that are strings are together, d being a dict
    # and of no class of the script's. The interpreter joins them, which
    # asks nothing of a key: it takes a string of any class for the
    # characters it holds, whatever the class says of its length, and
    # refuses what is no string by its type, whatever that says its class
    # is. Then the keys whose type is str, or made of it, are joined. So
    # nothing of the script's runs here, and nothing is raised. What is
    # joined is as long as the keys of the one dict, which the script
    # holds, and is let go of at once; one key alone is not copied.
    try: return len(joined(d))
    except TypeError: return len(joined([k for k in d if issubclass(type(k),str)]))
def keyed(levels,k,room):
    # How long the keys of the dicts in levels are together, those that
    # are strings, each as often as it is there, added to k: what the
    # dicts the look passed came to already, which are left out here, the
    # fourth of each level and every sixty-first after it. A level is a
    # list of this launcher's own, of values a look has been through:
    # every level of a plain answer but its last, where a dict has no
    # keys (plain), or the dicts the copy of an answer is made of
    # (answer). The dicts of a level are added up 1,024 values at a time,
    # by the interpreter's own loops and with no call of this launcher's
    # for a dict whose keys are all strings: a walk through the answer
    # again, a step for each value, cost twice the look itself. And no
    # further than room, past which the answer is refused whatever is
    # left.
    for level in levels:
        if len(level)>3: del level[3::61]
        for i in range(0,len(level),1024):
            if k>room: return k
            dicts=[v for v in level[i:i+1024] if type(v) is dict]
            try: k+=sum(map(len,map(joined,dicts)))
            except TypeError: k+=sum(map(key_size,dicts))
    return k
def weigh(document,steps=1<<62):
    # The least length document is written in, a list or a dict that is in
    # it twice counted twice: a string as long as it is and its quotes, any
    # other value one character, a list or a dict its brackets, a key four
    # for its quotes, colon and space, and as long as it is when it is a
    # string. Lists and dicts are gone through as wire goes through them.
    # -1 when one holds itself, 0 when none is there twice, and None when
    # there is more to go through than steps values. length has the
    # length inside each list and dict done, and -1 for each the walk is
    # inside of; held are those, each with the length so far of the one
    # around it; and done keeps the ones done, so that none is taken for
    # another that was given its place in memory.
    leaves=frozenset((int,float,bool,type(None)))
    length={}; held=[]; done=[]; values=iter((document,)); here=None; n=0; twice=False
    while True:
        for x in values:
            t=type(x)
            if t is str: n+=len(x)+2; continue
            n+=1
            if t in leaves: continue
            if t is not dict and t is not list and t is not tuple and not isinstance(x,(dict,list,tuple)): continue
            known=length.get(id(x))
            if known is None:
                keys=0
                if t is dict:
                    inner=x.values(); keys=4*len(x)
                    try: keys+=sum(map(len,x))
                    except TypeError: pass
                elif isinstance(x,dict): inner=list(dict(x.items()).values()); keys=4*len(inner)
                else: inner=x
                steps-=len(inner)+1
                if steps<0: return None
                length[id(x)]=-1; held.append((values,here,n)); values=iter(inner); here=x; n=1+keys
                break
            if known<0: return -1
            n+=known; twice=True
        else:
            if not held: return n if twice else 0
            length[id(here)]=n; done.append(here)
            below=n; values,here,n=held.pop(); n+=below
def sized():
    # weigh of the answer being written, weighed once.
    if whole[1] is None: whole[1]=weigh(whole[0])
    return whole[1]
def unwritable():
    # Whether the answer holds a list or a dict in itself, or more than
    # once and is longer than limits.max_output_bytes whatever it holds.
    n=sized()
    return n<0 or n>most
def again():
    if unwritable(): raise Unwritable
def plain_check():
    # Whether an answer can be written as it is, without wire: when it is
    # dicts, lists and tuples of strings, numbers, booleans and None, every
    # one of exactly that type, with every float finite, wire changes nothing
    # that json writes, and walking a whole answer through it, a call for
    # each value, cost more than the script that made the answer. The answer
    # is looked through a level at a time, in one loop, with no call for a
    # value. It must also be nested far less deep than wire could follow
    # under the recursion limit as it is now, so that an answer wire would
    # have failed on still fails there: one nested deeper is left to wire, as
    # is whatever else this does not recognise. A transform's answer is
    # looked through no deeper than its metrics go (levels), the values of
    # their labels, so that what a script nested in one, which may hold
    # itself many times over, is not gone through here level after level.
    # A level is every value of the lists and dicts of the one above, one
    # that is there twice taken twice, so the levels of an answer that
    # holds one list many times over, or in itself, grow without end where
    # the script built little. So the values are counted, and each time
    # the count has grown fourfold, from 4096, the answer is weighed as
    # far as a sixty-fourth as many values go: that is all of one whose
    # levels are many times what the script built, and costs one that
    # holds nothing twice a look at one value in fifty. An answer too
    # large to be weighed so is weighed whole when more values are counted
    # than half of limits.max_output_bytes, most: it has two bytes at
    # least for each value in a list or a dict, one of its own and one of
    # the brackets or of the comma and space before it, and is longer than
    # the exporter takes. None says the answer is unwritable, and not to
    # be walked at all. The strings the look passes are added up, one
    # addition for each, and an answer that is plain is left with how
    # long its strings are together (whole[2]). Of each level of four
    # values or more that has another below it, the fourth value and
    # every sixty-first after it are looked at again, for the keys of
    # those that are dicts (key_size), in a loop of their own: one step
    # more for every dict in the loop over the level cost more than all
    # of this look. The fourth of the values of a metric that metric()
    # made is its labels. What those keys come to is added up as it is
    # (k), and as often as the level has values for each one looked at
    # (e), wide being how many values the level has; a level of no more
    # than sixty-four has the one value to look at, and no list is made
    # of it. Every level that has one below it is kept: where there are
    # such keys and, taken so, they and the strings are more than the
    # limit or within sixty-four characters of it, the keys of all their
    # dicts are added up (keyed), and the answer is left with how long
    # its strings and its keys are together.
    recursion_limit=sys.getrecursionlimit
    scalars=frozenset((int,bool,type(None)))
    def plain(document,levels=1<<30):
        level=[document]; room=half=most//2; look=4096; s=k=e=0; wide=1; kept=[]; keep=kept.append
        for _ in range(min(levels,recursion_limit()//2-10)):
            below=[]
            extend=below.extend
            for v in level:
                t=type(v)
                if t is str: s+=len(v); continue
                if t is dict:
                    extend(v.values())
                    if len(below)>room:
                        if unwritable(): return None
                        room=look=1<<62
                elif t is float:
                    # NaN and the infinities, which less themselves are NaN.
                    if v-v!=0: return False
                elif t is list or t is tuple:
                    extend(v)
                    if len(below)>room:
                        if unwritable(): return None
                        room=look=1<<62
                elif t not in scalars: return False
            if not below:
                if e and e+s+64>most>=s: s+=keyed(kept,k,most-s)
                whole[2]=s; return True
            keep(level)
            if wide>3:
                for v in level[3::61] if wide>64 else (level[3],):
                    if type(v) is dict: x=key_size(v); k+=x; e+=x*wide/((wide+57)//61)
            wide=len(below); room-=wide
            if half-room>look:
                look=(half-room)*4
                n=whole[1]=weigh(document,look>>8)
                if n is not None:
                    if n<0 or n>most: return None
                    look=1<<62
            level=below
        return False
    return plain
plain=plain_check()
del plain_check
def deep_check(deepest):
    # A request and an answer are read and written by json, which calls
    # itself for every list and dict inside another, and an interpreter
    # bounds how deep calls nest: by its recursion limit, 1000 unless a
    # script changed it, up to Python 3.11; from 3.12 by a limit of its own
    # for calls in C, which nothing a script does changes (10,000 of them in
    # a release build on Linux, and from 3.14 what the stack holds). So a
    # response nested as deep as the exporter decodes one, deepest, failed
    # with a RecursionError on its way to a script, and so did what a
    # pre-script left of it on its way back, where wire calls itself too.
    # Both are gone through here in one loop, the lists and dicts being read
    # or written kept in a list, as deep as they go. That is slower than
    # json, and is done only once json has refused for the depth: every
    # other request and answer is read and written as it always was.
    import re
    scanstring=json.decoder.scanstring
    quote=json.encoder.encode_basestring_ascii
    token=re.compile(r'[ \t\n\r]*(?:(")|([\[{])|([\]}])|[,:]|(-?(?:0|[1-9][0-9]*))((?:\.[0-9]+)?(?:[eE][-+]?[0-9]+)?)|(NaN|-?Infinity|true|false|null))').match
    words={'true':True,'false':False,'null':None,'NaN':float('nan'),'Infinity':float('inf'),'-Infinity':float('-inf')}
    def loads(text):
        # What json.loads reads of a request, which is JSON as the exporter
        # writes it: a string by json's own reading of one, a number as an
        # int unless it has a fraction or an exponent, and NaN and the
        # infinities by their names.
        whole=[]; inside=[]; at=whole; key=None; i=0
        while True:
            m=token(text,i)
            if m is None: break
            i=m.end()
            quoted,opens,closes,digits,rest,word=m.groups()
            if quoted:
                v,i=scanstring(text,i)
                # In a dict that has no key waiting for its value, a key.
                if key is None and at.__class__ is dict: key=v; continue
            elif opens: v=[] if opens=='[' else {}
            elif closes: at=inside.pop(); continue
            elif digits: v=float(digits+rest) if rest else int(digits)
            elif word: v=words[word]
            else: continue
            if at.__class__ is dict: at[key]=v; key=None
            else: at.append(v)
            if opens: inside.append(at); at=v
        if inside or len(whole)!=1 or text[i:].strip(' \t\n\r'): raise ValueError('the request is not one JSON value')
        return whole[0]
    def key_text(k):
        # A key as json writes it: one that is no string as json makes it
        # one, or refuses it. A string is counted with the answer's
        # strings (whole[2]), as long as it is: one of any class made of
        # str, by its type and by str's own length, as key_size counts.
        if issubclass(type(k),str): whole[2]+=str.__len__(k)
        if k.__class__ is str: return quote(k)
        return json.dumps({k:None},allow_nan=False)[1:-7]
    def dumps(document):
        # What json.dumps(wire(document),allow_nan=False) writes: a dict's
        # and a list's or a tuple's values in their order, and any other
        # value as wire and json write it, or refuse it.
        text=[]; put=text.append; inside=[]; none=inside
        v=document
        while True:
            if isinstance(v,dict): put('{'); inside.append([iter(v.items()),'}',''])
            elif isinstance(v,(list,tuple)): put('['); inside.append([iter(v),']',''])
            else: put(json.dumps(wire(v),allow_nan=False))
            # The answer is one dict deeper than what a script left in data.
            if len(inside)>deepest+1: raise too_deep()
            # Its strings are counted as wire meets them and its keys as
            # they are written (key_text), and it is not written on once
            # they are longer than an answer may be.
            if whole[2]>most: raise too_long('metrics' if 'metrics' in document else 'data')
            # The next value: of the innermost list or dict that has one
            # left, those that have none being closed.
            while inside:
                at=inside[-1]
                v=next(at[0],none)
                if v is not none: break
                put(at[1]); inside.pop()
            else: return ''.join(text)
            put(at[2]); at[2]=', '
            if at[1]=='}': put(key_text(v[0])); put(': '); v=v[1]
    return loads,dumps
deep_loads,deep_dumps=deep_check(deepest)
del deep_check
def flat(metrics):
    # A metric is flat: a name, a type, a value, a help and a timestamp,
    # each one value, and labels, a dict of one value each. A script that
    # appends to metrics itself can put a list or a dict where one value
    # belongs, which the exporter refuses, naming the metric and what it
    # found there by its kind and how many items it has, and under a key no
    # metric has, which it does not read. What is inside such a list or
    # dict it reads nowhere, so an answer that wire and json could not
    # follow for what one holds, nested deep or holding itself, is written
    # with None for each item of it: the exporter then says of it what it
    # says of any list or dict that stands where it does. An entry, its
    # labels, or a list or a dict in them that is in metrics many times
    # over is made once here and stands in what is made as often, so that
    # this takes no more than the script took to build them; made keeps
    # each with what was made of it, by what it is made as.
    made={}
    def once(make,v):
        got=made.get((make,id(v)))
        if got is None: got=made[make,id(v)]=(make(v),v)
        return got[0]
    def cut(v):
        if isinstance(v,dict): return dict.fromkeys(v)
        return [None]*len(v)
    def value(v):
        if isinstance(v,(dict,list,tuple)): return once(cut,v)
        return v
    def labels(v): return {n:value(x) for n,x in v.items()}
    def entry(m): return {k:once(labels,v) if k=='labels' and isinstance(v,dict) else value(v) for k,v in m.items()}
    return [once(entry,m) if isinstance(m,dict) else value(m) for m in metrics]
def answer(document):
    # An answer that is plain is written as it is; any other, and one whose
    # writing fails, goes through wire as every answer did, so that what is
    # written, or raised, is what it was. But what a pre-script left in data
    # nested deeper than wire and json follow it, which ended there with a
    # RecursionError, is written without them (deep_check), and so are a
    # transform's metrics, without what no metric has (flat). An answer
    # that holds a list or a dict in itself, or more than once and is
    # longer than limits.max_output_bytes whatever is in it (weigh), is
    # not walked through wire, which would copy it out whole: data like
    # that is refused, saying which of the two it is, and metrics are
    # written without what no metric has, as those wire cannot follow,
    # and refused when they are longer than the limit even so. What a
    # script left whose strings alone are longer than the limit, each as
    # often as it is written, is refused the same way, unwritten, by the
    # count of the walk that went through all of it (whole[2]): plain,
    # where the answer is plain, wire, where it went through wire to its
    # end, and otherwise what writes one nested too deep for wire, as it
    # writes. The keys of its dicts are counted with the strings where
    # the dicts looked at say they may be long (plain, and here for the
    # dicts of the copy, as plain does for a level; keyed), and by what
    # writes an answer nested too deep, key by key. A count that wire did
    # not finish is dropped: what is written then may be without what it
    # counted. An answer that is not a script's data or metrics, an error
    # or a word to the exporter, is written however long.
    left='metrics' if 'metrics' in document else 'data' if 'data' in document else None
    text=None; follow=False; whole[0]=document; whole[1]=None; whole[2]=0
    try:
        follow=plain(document,5) if left=='metrics' else plain(document)
        if follow and (whole[2]<=most or not left): text=json.dumps(document,allow_nan=False)
    except Exception: text=None; follow=False
    if text is None and follow is False:
        whole[2]=0; del made[:]
        try:
            copy=wire(document)
            n=len(made)
            if n>3 and whole[2]<=most:
                k=sum(map(key_size,made[3::61]))
                if k and k*n//((n+57)//61)+whole[2]+64>most: whole[2]+=keyed((made,),k,most-whole[2])
            if whole[2]<=most or not left: text=json.dumps(copy,allow_nan=False)
        except Unwritable: whole[2]=0
        except RecursionError:
            if not left: raise
            whole[2]=0
        finally: met.clear(); del made[:]
    # Outside the handler, so that what is raised here is raised alone.
    if text is None:
        if whole[2]>most: raise too_long(left)
        if left=='metrics':
            document=dict(document,metrics=flat(document['metrics']))
            if weigh(document)>most: raise too_long('metrics')
        else:
            n=sized()
            if n<0: raise too_deep()
            if n>most: raise too_long('data')
        text=deep_dumps(document)
    answers.write(text+'\n'); answers.flush()
# What a script logged with log(...), each line marked for the exporter to
# take out (transform/pythonlog.go), and how many lines it asked for: of a
# run, emptied when the next begins. The lines have bounds of their own,
# twenty of a run and 1,024 characters each, so that what a script prints,
# which is cut at 4 KiB, takes no room of theirs.
logged=[]; asked=[0]
# What the script of the run under way prints goes here, so that a failure
# can carry it (printed_text): of a run, emptied when the next begins.
printing=[None]
def printed_text(last=0):
    # The first 4 KiB of it, or, with last, its last characters that many:
    # what a script printed just before it failed is what explains that.
    sink=printing[0]
    if sink is None: return ''
    text=sink.getvalue()
    if last:
        if len(text)>last: text='(%d more characters before) ...'%(len(text)-last)+text[-last:]
    elif len(text)>4096: text=text[:4096]+'... (%d more characters)'%(len(text)-4096)
    return text
def logged_lines():
    if asked[0]>20: return ''.join(logged)+'\x00pue-log:warning\x00%d more lines the script logged are not written; a run writes 20\x00'%(asked[0]-20)
    return ''.join(logged)
def failed_check(most):
    # A script's error was written whole, however long: the traceback with
    # a message as long as the response, joined, written as JSON and sent,
    # each a copy of it, for the exporter to refuse a line past
    # limits.max_output_bytes as output over the limit and stop the worker
    # over it. But of an error past 1,500 bytes the exporter shows only the
    # exception's own line and the frames before it, each line by its first
    # 200 bytes (transform/scripterror.go, shownScriptError). So a long
    # error, and one whose line would be longer than the exporter takes, is
    # not written: the worker makes of it what the exporter would have
    # shown (cut) and writes that, which is within the limit, and carries
    # on. A traceback of ordinary length is joined and written as it
    # always was (failed).
    #
    # What cuts an error is its source here, compiled when an error first
    # needs it (cut): compiled at every start it was a tenth of what
    # starting a worker takes, for an error most workers never see. The
    # source is a raw string, so every backslash in it is the compiler's to
    # read, as it would be were this the launcher's own code.
    source=r'''def cut_check(most):
    import re,collections
    # What the exporter shows of an error and of a line of one, in bytes
    # (scriptErrorBytes, scriptLineBytes), and what it trims an error of
    # (strings.TrimSpace: the characters unicode.IsSpace names).
    whole,start=1500,200
    space='\t\n\v\f\r \x85\xa0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000'
    inked=re.compile('[^'+space+']').search
    halved=re.compile('[\ud800-\udfff]').search
    # Runs of pairs of halves, a thousand pairs at most at a time: the search
    # for a pattern that begins with what the first half is passes quickly
    # over what holds none.
    paired=re.compile('[\ud800-\udbff][\udc00-\udfff](?:[\ud800-\udbff][\udc00-\udfff]){0,1023}').finditer
    unindented=re.compile('^(?! )',re.M).search
    def read(t):
        # t as the exporter reads it from JSON, where a string with half a
        # surrogate pair in it is written with the half: U+FFFD for a half
        # alone, and of two halves the character they are of.
        return t.encode('utf-16-le','surrogatepass').decode('utf-16-le','replace')
    def size(s,a,b,halves=False):
        # How many bytes s[a:b] is in UTF-8, without a copy of all of it,
        # and as the exporter reads it where it holds halves of surrogate
        # pairs (halves): written as it is, a half is the three bytes
        # U+FFFD is, so the two of a pair are two bytes more than the four
        # of their character, a byte for each half of a run of pairs.
        n=0
        for i in range(a,b,65536): n+=len(s[i:min(i+65536,b)].encode('utf-8','surrogatepass'))
        if halves: n-=sum(m.end()-m.start() for m in paired(s,a,b))
        return n
    def inked_to(s):
        # Where the last character of s that is no space ends.
        i=len(s)
        while i>0:
            j=max(0,i-4096); t=s[j:i].rstrip(space)
            if t: return j+len(t)
            i=j
        return 0
    def cut(pieces):
        # The answer line of an error that pieces are the text of: what
        # shownScriptError makes of the whole text, trimmed, by the same
        # rules to the byte, so that the exporter's error is the one it
        # would have made had the text reached it. The text is the lines
        # of the pieces; own is the exception's own line, the first that
        # is not indented after the last that names a frame, or the last
        # line. Shown are the lines from own on, the first that fit in
        # half of whole, or in whole where there is no frame (first), and
        # of those before it the last that fit in the rest (before), each
        # by its first start bytes and its length, with how many lines
        # each part had where some are left out. A line takes its length
        # as the failure is recognised by it, with one byte for a number,
        # and its line break.
        #
        # No long piece is joined to another or copied: each is looked at
        # where the traceback module left it, by the lines that can still
        # be shown, the first after own and the last so far (last), and is
        # let go of before the next is made. A message of a hundred
        # megabytes is in memory as often as the traceback module makes it,
        # and its lines are counted, not gone through. Short pieces, the
        # frames of a long chain of exceptions or the lines of a note, are
        # looked at together, joined until they come to 64 KiB.
        lines=0; own=0; skipping=False; first=[]; used=0; full=False; before=[]
        last=collections.deque(); kept=0; text=[]; chars=0; halves=False
        def line(s,x,y,plain,known):
            # The line s[x:y] as it is shown: its text or its first start
            # bytes, cut between two characters; its length in bytes when
            # it is cut; and what it takes.
            r=known.get(x)
            if r is None:
                n=y-x if plain else size(s,x,y,halves)
                if n<=start: r=(read(s[x:y]) if halves else s[x:y],None,n+1)
                elif plain: r=(s[x:x+start],n,start+14)
                else:
                    head=s[x:x+start+1]; head=(read(head) if halves else head).encode('utf-8'); k=start
                    while head[k]&192==128: k-=1
                    r=(head[:k].decode('utf-8'),n,k+14)
                known[x]=r
            return r
        def back(s,a,z,plain,known):
            # The last lines of s[a:z], in their order, as many as can be
            # shown at most, and whether they are all of them.
            out=[]; t=0
            while True:
                x=max(s.rfind('\n',a,z)+1,a)
                r=line(s,x,z,plain,known); out.append(r); t+=r[2]
                if x==a or t>=2*whole: out.reverse(); return out,x==a
                z=x-1
        def take(s,a,b,ends):
            # s[a:b] is the next lines of the text: whole lines, the last
            # ended by the line break before b, or by b where the text ends.
            nonlocal lines,own,skipping,first,used,full,before,kept,text,chars,halves
            e=b if ends else b-1
            plain=s.isascii(); known={}; halves=not plain and halved(s) is not None
            if text is not None:
                # The text itself, while it may be one the exporter shows whole.
                chars+=b-a
                if chars>whole: text=None
                else: text.append(s[a:b])
            # The last line here that names a frame: own is after it.
            f=s.rfind('\n  File ',a,e)+1
            if not f: f=a if s.startswith('  File ',a,e) else -1
            x=a
            if f>=0:
                skipping=True; first=[]; used=0; full=False
                x=s.find('\n',f,e)+1 or None
            if skipping and x is not None:
                m=unindented(s,x,e)
                x=m and m.start()
                if m:
                    skipping=False; own=lines+s.count('\n',a,x)
                    before,whence=back(s,a,x-1,plain,known) if x>a else ([],True)
                    if whence: before=list(last)+before
            if not skipping and not full:
                room=whole//2 if own else whole
                while True:
                    y=s.find('\n',x,e)
                    if y<0: y=e
                    r=line(s,x,y,plain,known)
                    if first and used+r[2]>room: full=True; break
                    first.append(r); used+=r[2]
                    if y==e: break
                    x=y+1
            lines+=s.count('\n',a,e)+1
            recent,whence=back(s,a,e,plain,known)
            if not whence: last.clear(); kept=0
            last.extend(recent); kept+=sum(r[2] for r in recent)
            while kept-last[0][2]>=2*whole: kept-=last.popleft()[2]
        # The text is trimmed as the exporter trims it. What stands before
        # its first character that is no space is passed over; a piece is
        # held until another that is not blank follows it, and the blank
        # ones after it with it, so that the last of them is taken only as
        # far as its last character that is no space. A piece that does not
        # end a line, which the traceback module does not make, is joined
        # to the next. A string that holds half a surrogate pair is left as
        # it is, however long: what is shown of it and the lengths of its
        # lines are made of it as the exporter reads it (read, size).
        held=None; blank=[]; carried=''; short=[]; n=0
        def chunk(s):
            nonlocal held,carried
            if carried: s=carried+s; carried=''
            if not s.endswith('\n'): carried=s; return
            m=inked(s)
            if m is None:
                if held: blank.append(s)
                return
            if held:
                take(held[0],held[1],len(held[0]),False)
                for b in blank: take(b,0,len(b),False)
                blank.clear()
                held=(s,0)
            else: held=(s,m.start())
        for piece in pieces:
            # A long piece that is held is let go of with the next piece.
            if len(piece)<65536 and not (held and len(held[0])>=65536):
                short.append(piece); n+=len(piece)
                if n<65536: continue
                piece=None
            if short: chunk(''.join(short)); short.clear(); n=0
            if piece: chunk(piece)
        piece=None
        # The last line of the text ends with it.
        chunk(''.join(short)+'\n')
        if not held: return json.dumps({'ok':False,'error':''})
        take(held[0],held[1],inked_to(held[0]),True)
        held=None
        if text is not None:
            # A text of whole bytes or fewer is shown whole.
            text=read(''.join(text))
            if size(text,0,len(text))<=whole:
                written=json.dumps({'ok':False,'error':text})
                if len(written)<=most: return written
        if skipping:
            # No line after the last frame is not indented: the last is own.
            before=list(last); own=lines-1; first=[before.pop()]
        def shown(budget):
            # The error as it is shown in budget bytes, in parts: a string,
            # or a number that was measured, which the exporter writes as it
            # is and recognises the failure without (shownByWorker).
            room=budget//2 if own else budget
            n=1; u=first[0][2]
            while n<len(first) and u+first[n][2]<=room: u+=first[n][2]; n+=1
            i=len(before)
            while i>0 and u+before[i-1][2]<=budget: i-=1; u+=before[i][2]
            out=['... (',own,' lines)'] if len(before)-i<own else ['']
            for r in before[i:]+first[:n]:
                out[-1]+=('\n' if len(out)>1 or out[0] else '')+r[0]
                if r[1] is not None: out[-1]+='... ('; out+=[r[1],' bytes)']
            if n<lines-own: out[-1]+='\n... ('; out+=[lines-own,' lines)']
            return out
        # What the exporter would show is some 1,600 bytes, and as JSON at
        # most six times that. Under a limit too small for it the error is
        # what fits: shown in half the bytes, and half again, which leaves
        # out frames and then lines of the message, down to the exception's
        # own line by its start; and under a limit too small for that, as
        # many of that line's first characters as fit.
        budget=whole
        while True:
            written=json.dumps({'ok':False,'shown':shown(budget)})
            if len(written)<=most or not budget: break
            budget//=2
        n=len(first[0][0])
        while len(written)>most and n>=0:
            written=json.dumps({'ok':False,'error':first[0][0][:n]}); n-=1
        return written
    return cut
'''
    cutter=[]
    def cut(pieces):
        # The line of an error that is cut, by what source defines: compiled
        # for the first of them, and kept once it is whole, so that a fault
        # in making it leaves it to be made for the next.
        if not cutter:
            scope={'json':json}
            exec(compile(source,'<string>','exec'),scope)
            cutter.append(scope['cut_check'](most))
        return cutter[0](pieces)
    def line_of(pieces):
        # The answer line of an error pieces are the text of. An error of
        # 16,384 or fewer characters whose line is within the limit is
        # joined and written whole, the line it always was.
        # What the exporter shows of an error is within 16 KiB however it
        # is written, so no error that reached the exporter whole under a
        # smaller limit is cut here to less than was shown of it. The
        # pieces of any other error are cut one by one, unjoined, whatever
        # the limit is: the worker makes no line of megabytes for the
        # exporter to show a few lines of.
        pieces=iter(pieces); early=[]; n=0
        for piece in pieces:
            early.append(piece); n+=len(piece)
            if n>16384: break
        else:
            written=json.dumps({'ok': False, 'error': ''.join(early)})
            if len(written)<=most: return written
        piece=None
        def rest():
            early.reverse()
            while early: yield early.pop()
            yield from pieces
        return cut(rest())
    def named(kind):
        # A type as a traceback names it, by its first 80 characters, and
        # whatever asking a script's class for its name does.
        try:
            name,module=kind.__qualname__,kind.__module__
            if module not in ('builtins','__main__'): name=(module if type(module) is str else '<unknown>')+'.'+name
            if type(name) is str: return name[:80]
        except BaseException: pass
        return 'an exception'
    def failed(e,said=None):
        # Answers that the script failed with e: with said, the pieces of
        # the error's text, or with e's traceback (script_error, line_of).
        #
        # Making that line can fail too: the traceback module makes a copy
        # of the message, which limits.max_script_memory may not hold beside
        # the message, and whatever else is raised in here was raised with
        # nothing around it, so the interpreter ended, the run failed as a
        # worker's and not as the script's, and the next paid for another.
        # So whatever is raised, the answer is still the script's failure:
        # its exception's type, and that the text could not be written and
        # of what, which is all that is certain to fit in memory and in the
        # limit (as many of its first characters as fit, under a limit too
        # small for it). Nothing has been written when it is made, the line
        # being written here alone, and what the attempt held is let go of
        # with the fault, whose traceback holds it, before it is made.
        try: written=line_of(script_error(e) if said is None else said)
        except BaseException as fault: written=None; why=type(fault)
        if written is None:
            text='%s: (the text of this error could not be written: %s)'%(named(type(e)),named(why))
            n=len(text)
            while True:
                written=json.dumps({'ok': False, 'error': text[:n]})
                if len(written)<=most or not n: break
                n-=1
        # What the script logged before it failed, and the last 1,024
        # characters of what it printed, go with the failure, which is
        # often what explains it, where the line has the room: the failure
        # is never cut for it, and what was logged goes alone where both
        # do not fit.
        if written.endswith('}'):
            for with_printed in (True,False):
                try:
                    said=(printed_text(1024) if with_printed else '')+(logged_lines() if logged else '')
                    if not said: continue
                    more=written[:-1]+', "log": '+json.dumps(said)+'}'
                    if len(more)<=most: written=more; break
                except BaseException: pass
        answers.write(written+'\n'); answers.flush()
    return failed
failed=failed_check(most)
del failed_check
answer({'ok': True, 'ready': True})
while True:
    line=requests.readline()
    if not line: break
    # A run starts with nothing logged: a request that fails before its
    # script runs has no line of the run before it to carry.
    del logged[:]; asked[0]=0; printing[0]=None
    try:
        if no_room is not None: raise MemoryError()
        # A request nested deeper than json reads one is read without it.
        try: p=json.loads(line)
        except RecursionError: p=None
        if p is None: p=deep_loads(line)
        # The request's text is not kept while the script runs, and data
        # that is the body is the body's own string, not a copy.
        line=None
        if p.get('data_is_body'): p['data']=p['response']['body']
        if p.get('data_is_csv'):
            # CSV rows by header come as the header's columns once and each
            # row's cells, which is as long as the body; each row is made
            # the dict of every column the header names, '' for a cell the
            # row is short of, that the rows written out as dicts, as long
            # as the header times the rows, were read into.
            table=p['data']; named=list(zip(table['columns'],table['places']))
            p['data']=[{n:(r[i] if i<len(r) else '') for n,i in named} for r in table['rows']]
            table=named=None
        # The request is read: the script's time, limits.script_timeout,
        # starts when the exporter reads this line.
        answer({'started': True})
        metrics=[]
        def metric(name,type='gauge',value=0,labels=None,help=None,timestamp=None,_metrics=metrics):
            if not isinstance(name,str): raise ValueError('metric name %s is not a string'%shown(name))
            if type is None: type='gauge'
            if not isinstance(type,str): raise ValueError('metric %r type %s is not a string; give "gauge", "counter" or "untyped"'%(name,shown(type)))
            if help is not None and not isinstance(help,str): raise ValueError('metric %r help %s is not a string'%(name,shown(help)))
            if labels is None: labels={}
            if not isinstance(labels,dict): raise ValueError('metric %r labels must be a mapping of label names to values, not a %s'%(name,labels.__class__.__name__))
            # A label that is a string already is its own text, which is
            # what label_text returns for it: asking for each one, through
            # a generator, was a third of what a call of metric costs.
            texts={}
            for k,t in labels.items():
                if t.__class__ is not str:
                    t=label_text(k,t)
                    if t is None: continue
                texts[str(k)]=t
            labels=texts
            value=metric_number(name,'value',value)
            if timestamp is not None:
                # A datetime is the moment it names, which one without a
                # zone does not say.
                if hasattr(timestamp,'utcoffset') and hasattr(timestamp,'timestamp'):
                    if timestamp.utcoffset() is None: raise ValueError('metric %r timestamp is a datetime without a time zone, which is no single moment; give it one, as datetime.now(timezone.utc) has'%name)
                    timestamp=timestamp.timestamp()*1000
                timestamp=metric_number(name,'timestamp',timestamp)
                if timestamp!=timestamp or timestamp in (float('inf'),float('-inf')): raise ValueError('metric %r timestamp is not a number of milliseconds'%name)
                # Seconds, as time.time() gives them, read as milliseconds
                # are a day of January 1970 to March 1973, which no series
                # is of: the sample would be dropped by whatever stores it.
                if 1e9<=timestamp<1e11: raise ValueError('metric %r timestamp %s reads as seconds since the epoch; a timestamp is milliseconds, so multiply it by 1000, or pass a datetime with a time zone'%(name,shown(timestamp)))
                timestamp=int(timestamp)
            _metrics.append({'name':name,'type':type,'value':value,'labels':labels,'help':help or '','timestamp':timestamp})
        def fail(message): raise RuntimeError(str(message))
        def log_line(message,level='info'):
            # A line of the exporter's log at a level, where print is at
            # debug only: handed back after what the script printed, or
            # with its failure (logged, above).
            if level not in ('debug','info','warning','error'): raise ValueError('log level %s is not one of "debug", "info", "warning" and "error"'%shown(level))
            asked[0]+=1
            if asked[0]>20: return
            text=str(message).replace('\x00','\ufffd')
            if len(text)>1024: text=text[:1024]+'... (%d more characters)'%(len(text)-1024)
            logged.append('\x00pue-log:%s\x00%s\x00'%(level,text))
        scope={'__builtins__':builtins,'__name__':'__collector__','sys':sys,'json':json,'builtins':builtins,'contextlib':contextlib,'io':io,'os':os,
               'metric':metric,'fail':fail,'log':log_line,'parse_bytes':parse_bytes,'parse_duration':parse_duration,'parse_time':parse_time,'parse_percent':parse_percent,'parse_quantity':parse_quantity,'Response':Response,'response':Response(p['response']),'target':p['target'],'collector':p['collector'],'params':p.get('params') or {},'scrape_time':p.get('scrape_time'),'last_success':p.get('last_success'),'steps':p.get('steps'),'data':p['data'],'metrics':metrics}
        # transform.state: what the script's last run for this target left
        # in state, which the exporter keeps (transform/pythonstate.go).
        keeps='state' in p
        if keeps: scope['state']=p['state']
        sink=printing[0]=io.StringIO()
        # The script's source, for its lines in a traceback.
        linecache.cache['<collector-python>']=(len(p['script']),None,p['script'].splitlines(True),'<collector-python>')
        with contextlib.redirect_stdout(sink), contextlib.redirect_stderr(sink):
            exec(compile(p['script'],'<collector-python>','exec'),scope,scope)
        log=printed_text()
        if logged: log+=logged_lines()
        result={'ok':True,'log':log}
        if p.get('mode')=='data': result['data']=scope.get('data')
        else: result['metrics']=metrics
        if keeps:
            # As JSON in a string, which is written whatever else the
            # answer holds, and is small: a dict, of what JSON carries,
            # within 64 KiB.
            left=scope.get('state')
            if type(left) is not dict: raise TypeError('state is a %s when the script ends; it is the dict the exporter keeps for the script\'s next run, so change what is in it and leave it a dict'%left.__class__.__name__)
            try: kept=json.dumps(left,allow_nan=False)
            except (TypeError,ValueError) as e: raise TypeError('state holds what cannot be kept for the script\'s next run: %s; a str, an int, a float that is a number, a bool, None, a list and a dict with str keys can'%str(e)[:200]) from None
            if len(kept)>65536: raise OverflowError('state is %d bytes as JSON when the script ends, and the exporter keeps at most 65536 for a script and target; keep less in it'%len(kept))
            result['state']=kept
        try: answer(result)
        except TypeError as e:
            # What JSON cannot carry is said in a line, not as the frames
            # of the json module, which name nothing of the script's.
            m=str(e)
            if not (m.startswith('Object of type ') and m.endswith(' is not JSON serializable')): raise
            left='data' if p.get('mode')=='data' else 'metrics'
            failed(e,('TypeError: what the script left in %s holds a %s, which cannot be handed back to the exporter: a str, an int, a float, a bool, None, a list, a tuple and a dict can; make it one of those, as list(a_set), str(a_date) or float(a_decimal) do'%(left,m[len('Object of type '):-len(' is not JSON serializable')][:80]),))
    except MemoryError as e:
        if no_room is not None: failed(e,(no_room,)); continue
        failed(e,('MemoryError: the script ran out of memory under limits.max_script_memory (%d bytes)'%max_memory,) if max_memory>0 else None)
    except BaseException as e:
        # A script that reads state without transform.state has no such
        # name: its error says what gives it one, on the script's own line.
        if isinstance(e,NameError) and str(e)=="name 'state' is not defined" and 'state' not in p:
            e.args=("name 'state' is not defined: a script has state, the dict kept between its runs, when its collector sets transform.state: true",)
        failed(e)
