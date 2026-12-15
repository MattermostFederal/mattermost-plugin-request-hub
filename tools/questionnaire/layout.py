"""Page layout shared by the questionnaire generators: the title band,
request-details grid, numbered sections and questions, each a fillable
field."""
from reportlab.lib.colors import HexColor, white
from reportlab.lib.pagesizes import letter
from reportlab.lib.utils import simpleSplit

NAVY = HexColor("#1E325C")
ACCENT = HexColor("#1C58D9")
INK = HexColor("#1F2430")
MUTED = HexColor("#5C6373")
RULE = HexColor("#D5D9E2")
CARD = HexColor("#F5F7FB")
FIELD_BG = HexColor("#FFFFFF")
FIELD_BORDER = HexColor("#AEB6C6")

W, H = letter
M = 50  # side margin
CW = W - 2 * M
TOP = H - 50
BOTTOM = 60

ANSWER_H = 48
GRID_FIELD_H = 20
GRID_MULTI_H = 36


class Layout:
    def __init__(self, c, total_pages, doc):
        self.c = c
        self.doc = doc
        self.total = total_pages
        self.page = 1
        self.y = None
        self.first_page()

    # ---- page furniture ----
    def first_page(self):
        c = self.c
        band = 92
        c.setFillColor(NAVY)
        c.rect(0, H - band, W, band, stroke=0, fill=1)
        c.setFillColor(ACCENT)
        c.rect(0, H - band - 4, W, 4, stroke=0, fill=1)
        c.setFillColor(HexColor("#AFC3EE"))
        c.setFont("Helvetica-Bold", 9)
        c.drawString(M, H - 26, "MATTERMOST  |  REQUEST HUB")
        c.setFillColor(white)
        c.setFont("Helvetica-Bold", 24)
        c.drawString(M, H - 52, self.doc["title"])
        c.setFont("Helvetica", 10)
        c.setFillColor(HexColor("#DDE5F5"))
        c.drawString(M, H - 70, self.doc["subtitle"])
        self.y = H - band - 20
        self.para(self.doc["intro"], "Helvetica", 9.5, MUTED, CW, 13)
        self.y -= 6

    def footer(self):
        c = self.c
        c.setStrokeColor(RULE)
        c.setLineWidth(0.6)
        c.line(M, 42, W - M, 42)
        c.setFont("Helvetica", 8)
        c.setFillColor(MUTED)
        c.drawString(M, 30, self.doc["footer"])
        c.drawRightString(W - M, 30, f"Page {self.page} of {self.total}")

    def new_page(self):
        self.footer()
        self.c.showPage()
        self.page += 1
        self.y = TOP

    def ensure(self, h):
        if self.y - h < BOTTOM:
            self.new_page()

    # ---- primitives ----
    def para(self, text, font, size, color, width, leading, x=M):
        lines = simpleSplit(text, font, size, width)
        self.c.setFont(font, size)
        self.c.setFillColor(color)
        for ln in lines:
            self.y -= leading
            self.c.drawString(x, self.y + 3, ln)
        return len(lines) * leading

    def field(self, name, x, y, w, h, kind, tooltip, required=False):
        c = self.c
        c.setFillColor(FIELD_BG)
        c.setStrokeColor(FIELD_BORDER)
        c.setLineWidth(0.8)
        c.rect(x, y, w, h, stroke=1, fill=1)
        form = c.acroForm
        common = dict(name=name, tooltip=tooltip, x=x, y=y, width=w, height=h,
                      borderColor=FIELD_BORDER, fillColor=FIELD_BG, textColor=INK,
                      borderWidth=0.8, borderStyle="solid", forceBorder=True,
                      fontName="Helvetica", fontSize=10)
        req = " required" if required else ""
        if isinstance(kind, tuple):
            form.choice(options=["Select one"] + list(kind), value="Select one", fieldFlags="combo" + req, **common)
        elif kind == "multi":
            form.textfield(fieldFlags="multiline" + req, maxlen=100000, **common)
        else:
            form.textfield(fieldFlags=req.strip(), maxlen=10000, **common)

    def section_header(self, num, title, note=None):
        need = 34 + (16 if note else 0) + ANSWER_H + 40  # keep header with first item
        self.ensure(need)
        self.y -= 10
        c = self.c
        # number badge
        tx = M
        if num:
            c.setFillColor(ACCENT)
            c.roundRect(M, self.y - 20, 22, 22, 5, stroke=0, fill=1)
            c.setFillColor(white)
            c.setFont("Helvetica-Bold", 11)
            c.drawCentredString(M + 11, self.y - 13.5, num)
            tx = M + 32
        c.setFillColor(NAVY)
        c.setFont("Helvetica-Bold", 14)
        c.drawString(tx, self.y - 14.5, title)
        self.y -= 28
        if note:
            c.setFont("Helvetica-Oblique", 9)
            c.setFillColor(MUTED)
            self.y -= 4
            c.drawString(M, self.y, note)
            self.y -= 8

    def grid(self, items, prefix_label=None):
        """Two-column label/field grid inside a card."""
        rows = []
        i = 0
        while i < len(items):
            it = items[i]
            if it[3] and i + 1 < len(items) and items[i + 1][3]:
                rows.append([it, items[i + 1]])
                i += 2
            else:
                rows.append([it])
                i += 1
        pad = 12
        gap = 14
        def row_h(r):
            return 12 + (GRID_MULTI_H if any(f[2] == "multi" for f in r) else GRID_FIELD_H) + 6
        total = sum(row_h(r) for r in rows) + pad * 2 - 6
        self.ensure(total)
        c = self.c
        c.setFillColor(CARD)
        c.setStrokeColor(RULE)
        c.roundRect(M, self.y - total, CW, total, 6, stroke=1, fill=1)
        yy = self.y - pad
        inner = CW - 2 * pad
        for r in rows:
            rh = row_h(r)
            colw = inner if len(r) == 1 and not r[0][3] else (inner - gap) / 2
            for j, (name, label, kind, _, *rest) in enumerate(r):
                x = M + pad + j * (colw + gap)
                c.setFont("Helvetica-Bold", 8.5)
                c.setFillColor(MUTED)
                c.drawString(x, yy - 9, label.upper())
                fh = GRID_MULTI_H if kind == "multi" else GRID_FIELD_H
                self.field(name, x, yy - 12 - fh, colw, fh, kind, label, bool(rest and rest[0]))
            yy -= rh
        self.y -= total + 6

    def question(self, num, text, kind="multi", name=None, required=False, tooltip=None):
        qw = CW - 40
        lines = simpleSplit(text, "Helvetica", 10, qw)
        qh = len(lines) * 13
        ah = ANSWER_H if kind == "multi" else 22
        total = 10 + qh + 8 + ah + 10
        self.ensure(total)
        c = self.c
        top = self.y
        c.setFont("Helvetica-Bold", 10)
        c.setFillColor(ACCENT)
        c.drawString(M, top - 13, num)
        c.setFont("Helvetica", 10)
        c.setFillColor(INK)
        yy = top - 3
        for ln in lines:
            yy -= 13
            c.drawString(M + 32, yy + 3, ln)
        fy = yy - 6 - ah
        fw = 200 if isinstance(kind, tuple) else CW - 32
        self.field(name or "q" + num.replace(".", "_"), M + 32, fy, fw, ah, kind,
                   tooltip or f"{num} {text}", required)
        self.y = fy - 12
