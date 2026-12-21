"""Build the embedded district polygons from AreaCity ok_geo.csv (GCJ-02)."""
import csv, gzip, sys
csv.field_size_limit(100000000)

def simplify(points, start, end, out):
    x, y = points[start]
    dx, dy = points[end][0]-x, points[end][1]-y
    norm = dx*dx + dy*dy
    best = 4**2  # units of 0.0001 degree
    split = None
    for i in range(start+1, end):
        a, b = points[i][0]-x, points[i][1]-y
        proj = a*dx + b*dy
        if proj <= 0:
            dist = a*a + b*b
        elif proj >= norm:
            dist = (a-dx)**2 + (b-dy)**2
        else:
            dist = (a*dy-b*dx)**2/norm
        if dist > best:
            best, split = dist, i
    if split is None:
        out.append((x,y))
    else:
        simplify(points, start, split, out)
        simplify(points, split, end, out)

with open(sys.argv[1],encoding='utf-8-sig') as src, gzip.GzipFile('districts.gz','wb',mtime=0) as dst:
    rows = [r for r in csv.DictReader(src) if r['polygon'] and r['polygon']!='EMPTY']
    for r in sorted(rows,key=lambda r:r['deep'],reverse=True):
        name = ''.join(dict.fromkeys(r['ext_path'].split()))
        for poly in r['polygon'].split(';'):
            pts = [tuple(round(float(v)*10000) for v in p.split()) for p in poly.split(',')]
            if pts[0]!=pts[-1]:
                pts.append(pts[0])
            thin = []
            simplify(pts,0,len(pts)-1,thin)
            if len(thin)>=3:
                dst.write((name+' '+' '.join('%d %d'%p for p in thin)+'\n').encode())
