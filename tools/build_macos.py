"""Build unsigned macOS test archives from the same bundled frontend as Windows."""
from pathlib import Path
from zipfile import ZipFile, ZipInfo, ZIP_DEFLATED
import os
import plistlib
import subprocess
import sys

from notices import ROOT, go_notices, npm_notices, project_environment

VERSION = '0.5.2'
TAGS = 'production,purego'
APP = '摄影手记.app/Contents/'
PLIST = dict(
    CFBundleName='摄影手记', CFBundleDisplayName='摄影手记', CFBundleExecutable='PhotoNotes',
    CFBundleIdentifier='studio.photo.notes', CFBundleInfoDictionaryVersion='6.0',
    CFBundlePackageType='APPL', CFBundleShortVersionString=VERSION, CFBundleVersion='10',
    NSHighResolutionCapable=True, NSPrincipalClass='NSApplication',
)

def add(z, name, data, executable=False):
    info=ZipInfo(name)
    info.create_system=3
    info.external_attr=(0o100755 if executable else 0o100644)<<16
    info.compress_type=ZIP_DEFLATED
    z.writestr(info,data)

def build(arch, label):
    exe=ROOT / 'build' / ('darwin-'+arch+'-check')
    exe.parent.mkdir(exist_ok=True)
    env=dict(os.environ, GOOS='darwin',GOARCH=arch,CGO_ENABLED='0')
    subprocess.run(['go','build','-mod=readonly','-tags',TAGS,'-trimpath','-ldflags','-s -w','-o',str(exe),'.'],cwd=ROOT,env=env,check=True)
    data=exe.read_bytes()
    assert data[:4]==b'\xcf\xfa\xed\xfe'
    cpu=int.from_bytes(data[4:8],'little')
    assert cpu=={'arm64':0x0100000c,'amd64':0x01000007}[arch]
    parts,wails=go_notices(arch,TAGS,'darwin')
    notes='\n\n'.join(['THIRD-PARTY NOTICES macOS '+arch,*parts,*npm_notices(wails)])
    archive=ROOT/'release'/f'摄影手记-{VERSION}-macOS-{label}-test.zip'
    archive.parent.mkdir(exist_ok=True)
    intro=('摄影手记 '+VERSION+' / macOS '+label+'\n\n'
           '这是从 Windows 交叉构建的测试包。未做开发者签名、公证或 Mac 实机验证，系统可能会阻止运行。\n'
           '仅建议在独立测试环境验证。若系统不接受该包，请等待本机签名版本。\n'
           '解压后应用为 摄影手记.app。数据默认在 ~/Library/Application Support/PhotoNotes。\n'
           '编辑 JPEG、PNG 和松下 RW2 需另装含命令行工具的 PhotoCraft.app 到 /Applications。编辑工程与成片在工作区根目录的 edits 下，请单独备份。\n'
           '本机独立保存，和 Windows 不自动同步。通过本地数据菜单交换资料库 JSON。图库路径和封面不随 JSON 迁移。\n'
           'JPEG、PNG 和部分 RAW 内嵌预览。C 双图对照，Shift + 1–5 评级，1–3 选片，0 重置。\n')
    with ZipFile(archive,'w') as z:
        add(z,APP+'Info.plist',plistlib.dumps(PLIST))
        add(z,APP+'MacOS/PhotoNotes',data,True)
        add(z,APP+'Resources/THIRD-PARTY-NOTICES.txt',notes)
        add(z,'请先阅读.txt',intro)
    with ZipFile(archive) as z:
        assert z.testzip() is None
        name=plistlib.loads(z.read(APP+'Info.plist'))['CFBundleExecutable']
        assert z.getinfo(APP+'MacOS/'+name).external_attr>>16 & 0o111
    print(archive.name,archive.stat().st_size,flush=True)

if __name__=='__main__':
    project_environment()
    if '--skip-frontend' not in sys.argv:
        subprocess.run(['npm.cmd' if os.name=='nt' else 'npm','--prefix','frontend','run','build'],cwd=ROOT,check=True)
    for arch,label in [('arm64','AppleSilicon'),('amd64','Intel')]:
        build(arch,label)
