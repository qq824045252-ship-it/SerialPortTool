import re
with open('src/serial_assistant/static/index.html', 'r', encoding='utf-8') as f:
    content = f.read()

# Extract the script block
m = re.search(r'<script>(.*?)</script>', content, re.DOTALL)
if not m:
    print('No script block found')
    exit(1)

js = m.group(1)
lines = js.split('\n')

# Simple brace tracking with awareness of strings and comments
stack = []
problems = []
for i, line in enumerate(lines, 1):
    stripped = line.strip()
    if not stripped:
        continue
    
    # Skip comments
    if stripped.startswith('//'):
        continue
    
    # Track braces in code (very basic)
    in_string = False
    string_char = None
    j = 0
    while j < len(stripped):
        ch = stripped[j]
        if not in_string:
            if ch in '\"\'\`':
                in_string = True
                string_char = ch
            elif ch == '{':
                stack.append((i, j, line))
            elif ch == '}':
                if not stack:
                    problems.append((i, 'Unmatched }'))
                else:
                    stack.pop()
        else:
            if ch == string_char and (j == 0 or stripped[j-1] != '\\'):
                in_string = False
                string_char = None
        j += 1

if problems:
    for p in problems:
        print(f'Line {p[0]}: {p[1]}')
        if p[0] <= len(lines):
            print(f'  -> {lines[p[0]-1]}')
else:
    print('No unmatched braces found')
    
if stack:
    print(f'\nStill open braces: {len(stack)}')
    for s in stack[-5:]:
        print(f'  Opened at line {s[0]}')
