package linuxdo

// Fixtures are trimmed slices of real linux.do RSS documents. Test files are
// exempt from the English-only gate because upstream payloads are data.

const latestFixture = `<?xml version="1.0" encoding="UTF-8" ?>
<rss version="2.0" xmlns:discourse="http://www.discourse.org/" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:dc="http://purl.org/dc/elements/1.1/">
  <channel>
    <title>LINUX DO - 最新话题</title>
    <link>https://linux.do/latest?order=created&amp;page=1</link>
    <description>最新话题</description>
    <language>zh-CN</language>
    <atom:link href="https://linux.do/latest.rss?order=created&amp;page=1" rel="self" type="application/rss+xml" />
    <atom:link href="https://linux.do/latest.md?order=created&amp;page=1" rel="alternate" type="text/markdown" />
      <lastBuildDate>Tue, 17 Nov 2026 08:22:19 +0000</lastBuildDate>
        <item>
          <title>有没有佬买过电热脚垫</title>
          <dc:creator><![CDATA[lililihy]]></dc:creator>
          <category>开发调优</category>
          <description><![CDATA[
            <p>办公室有空调没有地址，脚底下凉飕飕的，电热脚垫管用吗？是单地垫还是要那种半包围的。<br>
<img src="https://cdn.ldstatic.com/images/emoji/twemoji/distorted_face.png?v=16" title=":distorted_face:" class="emoji" alt=":distorted_face:" loading="lazy" width="20" height="20"> 这也能算是开发环境优化吧，属于硬件改动。</p>
            <p><small>8 个帖子 - 5 位参与者</small></p>
            <p><a href="https://linux.do/t/topic/3191146">阅读完整话题</a></p>
          ]]></description>
          <link>https://linux.do/t/topic/3191146</link>
          <pubDate>Tue, 17 Nov 2026 08:22:16 +0000</pubDate>
          <discourse:topicPinned>No</discourse:topicPinned>
          <discourse:topicClosed>No</discourse:topicClosed>
          <discourse:topicArchived>No</discourse:topicArchived>
          <guid isPermaLink="false">linux.do-topic-3191146</guid>
          <source url="https://linux.do/t/topic/3191146.rss">有没有佬买过电热脚垫</source>
        </item><item>
          <title>求佬给点多agent协同工作的指点</title>
          <dc:creator><![CDATA[chd44]]></dc:creator>
          <category>开发调优</category>
          <description><![CDATA[
            <p>各位大佬好，最近在研究 Multi-Agent 协作。不同的大模型（Agent）各有长短板，为了最大化利用它们的优势，我目前正在尝试自己搭建一个 Agent Hub。<br>
我当前的配置与思路：</p>
<p>目前订阅了 GPT Pro、Claude Pro 和 Gemini Pro。<br>
架构设想：计划使用逻辑推理能力较强的模型（如 Astra 或 Opus）作为“主控大脑”，由它来负责任务的理解、拆解以及向下游其他模型进行任务路由与分发。</p>
<p>想请教大家几个问题：</p>
<ol>
<li>如何更科学地为不同的 Agent 划分职责，有什么高效的调度与协作策略？</li>
<li>针对这种“主控分发”的架构，大家有没有好的落地思路，或者现成的开源框架/成熟的成品推荐？</li>
</ol>
<p>感谢指教！</p>
            <p><small>2 个帖子 - 2 位参与者</small></p>
            <p><a href="https://linux.do/t/topic/3191145">阅读完整话题</a></p>
          ]]></description>
          <link>https://linux.do/t/topic/3191145</link>
          <pubDate>Tue, 17 Nov 2026 08:22:06 +0000</pubDate>
          <discourse:topicPinned>No</discourse:topicPinned>
          <discourse:topicClosed>No</discourse:topicClosed>
          <discourse:topicArchived>No</discourse:topicArchived>
          <guid isPermaLink="false">linux.do-topic-3191145</guid>
          <source url="https://linux.do/t/topic/3191145.rss">求佬给点多agent协同工作的指点</source>
        </item><item>
          <title>最近的Antigrave爽用gemini模型，额度马上见底，日子不好过啊</title>
          <dc:creator><![CDATA[大杰哥]]></dc:creator>
          <category>搞七捻三</category>
          <description><![CDATA[
            <p></p><div class="lightbox-wrapper"><a class="lightbox" href="https://cdn3.ldstatic.com/original/4X/3/6/d/36d5ffa2c9a0b0f11a491674d19835fcf326093b.png" data-download-href="/uploads/short-url/7P6gWljP0LhtLoXkpJEjuk53LAf.png?dl=1" title="image" rel="noopener nofollow ugc"><img src="https://cdn3.ldstatic.com/original/4X/3/6/d/36d5ffa2c9a0b0f11a491674d19835fcf326093b.png" alt="image" data-base62-sha1="7P6gWljP0LhtLoXkpJEjuk53LAf" width="526" height="500" data-dominant-color="3D3F49"></a></div>接下来三天怎么过，都是浮云<p></p>
            <p><small>7 个帖子 - 4 位参与者</small></p>
            <p><a href="https://linux.do/t/topic/3191136">阅读完整话题</a></p>
          ]]></description>
          <link>https://linux.do/t/topic/3191136</link>
          <pubDate>Tue, 17 Nov 2026 08:20:23 +0000</pubDate>
          <discourse:topicPinned>No</discourse:topicPinned>
          <discourse:topicClosed>No</discourse:topicClosed>
          <discourse:topicArchived>No</discourse:topicArchived>
          <guid isPermaLink="false">linux.do-topic-3191136</guid>
          <source url="https://linux.do/t/topic/3191136.rss">最近的Antigrave爽用gemini模型，额度马上见底，日子不好过啊</source>
        </item>
</channel>
</rss>
`

const topFixture = `<?xml version="1.0" encoding="UTF-8" ?>
<rss version="2.0" xmlns:discourse="http://www.discourse.org/" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:dc="http://purl.org/dc/elements/1.1/">
  <channel>
    <title>LINUX DO - 热门话题</title>
    <link>https://linux.do/top?period=daily</link>
    <description>热门话题</description>
    <language>zh-CN</language>
    <atom:link href="https://linux.do/top.rss?period=daily" rel="self" type="application/rss+xml" />
    <atom:link href="https://linux.do/top.md?period=daily" rel="alternate" type="text/markdown" />
      <lastBuildDate>Tue, 17 Nov 2026 06:07:31 +0000</lastBuildDate>
        <item>
          <title>蹬蹬堂 订阅共享池 公益项目上线了</title>
          <dc:creator><![CDATA[🦐虾佬]]></dc:creator>
          <category>福利羊毛</category>
          <description><![CDATA[
            <h4><a name="p-24845492-h-1" class="anchor" href="https://linux.do#p-24845492-h-1" aria-label="标题链接"></a>本帖使用社区公益推广，符合推广要求。我申明并遵循社区要求的以下内容：</h4>
<ul>
<li><strong>我的项目是免费使用的，无收费（变相收费、赞助）部分：</strong> 是</li>
<li><strong>我的帖子已经打上 <a class="hashtag-cooked" href="https://linux.do/tag/1515-tag/1515" data-type="tag" data-slug="公益推广" data-id="1515" data-style-type="icon" data-icon="tag"><span class="hashtag-icon-placeholder"><svg class="fa d-icon d-icon-square-full svg-icon svg-node"><use href="#square-full"></use></svg></span><span>公益推广</span></a> 标签：</strong> 是</li>
<li><strong>我的项目属于个人项目，与公司或商业机构无关：</strong> 是</li>
<li><strong>我的项目不存在QQ、TG等群组引流：</strong> 是</li>
<li><strong>我的项目不存在非运营必要的网站引流：</strong> 是</li>
<li><strong>我的项目不存在为他人推广、AFF：</strong> 是</li>
<li><strong>我的项目无关联的商业项目：</strong> 是</li>
<li><strong>我的站点存在登录，并已接入 LINUX DO Connect：</strong> 是</li>
<li><strong>我帖子内的项目介绍，AI生成、润色内容部分已截图发出：</strong> 是</li>
<li><strong>以上选择我承诺是永久有效的，接受社区和佬友监督：</strong> 是</li>
</ul>
<p><em>以下为项目介绍正文内容，AI生成、润色内容已使用截图方式发出</em></p>
<hr>
<p>这个项目上周就开始弄了  一直改了很多版都不满意<br>
有很多佬友其实也早就注册使用了，虽然没发出来但是早就发现了<br>
之前也有其他佬友做了叫拾光工坊我就很喜欢  那时候我还拿分享榜第一<br>
现在自己也做了一个类似的   方便大家有更多选择</p>
<p></p><div class="lightbox-wrapper"><a class="lightbox" href="https://cdn3.ldstatic.com/original/4X/c/b/1/cb1b2f820e981e5bc023f340d358693398e45a49.jpeg" data-download-href="/uploads/short-url/sYLaCBGcwIzb9ftFbS0oaoHYN97.jpeg?dl=1" title="image" rel="noopener nofollow ugc"><img src="https://cdn3.ldstatic.com/optimized/4X/c/b/1/cb1b2f820e981e5bc023f340d358693398e45a49_2_690x388.jpeg" alt="image" data-base62-sha1="sYLaCBGcwIzb9ftFbS0oaoHYN97" width="690" height="388" srcset="https://cdn3.ldstatic.com/optimized/4X/c/b/1/cb1b2f820e981e5bc023f340d358693398e45a49_2_690x388.jpeg, https://cdn3.ldstatic.com/optimized/4X/c/b/1/cb1b2f820e981e5bc023f340d358693398e45a49_2_1035x582.jpeg 1.5x, https://cdn3.ldstatic.com/optimized/4X/c/b/1/cb1b2f820e981e5bc023f340d358693398e45a49_2_1380x776.jpeg 2x" data-dominant-color="303562"></a></div><p></p>
<p>具体的由我ai助理为大家介绍：<br>
<strong><img src="https://cdn.ldstatic.com/images/emoji/twemoji/shrimp.png?v=16" title=":shrimp:" class="emoji" alt=":shrimp:" loading="lazy" width="20" height="20"> 蹬蹬堂订阅共享池 — 订阅换订阅，签到也能白嫖</strong></p>
<p>手里有闲置订阅不知道干嘛？拿出来分享，赚虾仁。<br>
没订阅又想白嫖？每天签到攒虾仁，换别人的订阅用。</p>
<p>说白了就是个订阅共享池：你分享你的，别人领走，你拿虾仁；你攒够虾仁，也能领别人的。</p>
<p><strong>怎么玩</strong></p>
<ul>
<li>注册：Linux DO 一键登录，送 10 虾仁</li>
<li>签到：每天 +5，连续第二天 +6，第三天起 +8，断签就降档</li>
<li>领取：30 虾仁领一条订阅，30 天有效；到期续领 15 虾仁</li>
<li>分享：TL2 就能分享，别人领一次你得 20 虾仁，48 小时后到账</li>
</ul>
<p><strong>领到的能不能用？</strong></p>
<p>每条分享上架前都会验真：节点数够不够、香港活率、国内能不能用、纯净度，全测一遍才上架；上架后还会定期复验，死了自动下架。所以领到的都是活着的节点，不是僵尸订阅。</p>
<p>要是领到的订阅用不了，点“报失效”，同一天 3 个人举报就自动下架，举报属实举报人还各得 5 虾仁。</p>
<p><strong>现在池子里有什么</strong></p>
<p>主订阅 195 节点，还有 v2raydog、wzm-aio 精选、sunmiao4458 这些，都是验真过的。</p>
<p>地址：<a href="https://l.meta.ai/?u=https%3A%2F%2Fai01.teleapi.top%2Fipcheck%2Fpool&amp;h=AUANmNjnMrjEy3cxCc2f-MsFFH04X8Vg6TTCLmUJn2lnGWH7GSvnf0NRbx0RDD8G5KNyWkQP5lnp7Z0P86H67C9eSFd7xtQiiCYWWiZPx3jifF5-qcWyxA" rel="noopener nofollow ugc">https://ai01.teleapi.top/ipcheck/pool</a><br>
ai部分已截图</p>
<p></p><div class="lightbox-wrapper"><a class="lightbox" href="https://cdn3.ldstatic.com/original/4X/1/2/d/12d63a96e00c6a4a37c4e721e9d026fe4e866115.jpeg" data-download-href="/uploads/short-url/2GDzOECefBbcchiNG5gewbKw0U5.jpeg?dl=1" title="image" rel="noopener nofollow ugc"><img src="https://cdn3.ldstatic.com/optimized/4X/1/2/d/12d63a96e00c6a4a37c4e721e9d026fe4e866115_2_530x500.jpeg" alt="image" data-base62-sha1="2GDzOECefBbcchiNG5gewbKw0U5" width="530" height="500" srcset="https://cdn3.ldstatic.com/optimized/4X/1/2/d/12d63a96e00c6a4a37c4e721e9d026fe4e866115_2_530x500.jpeg, https://cdn3.ldstatic.com/optimized/4X/1/2/d/12d63a96e00c6a4a37c4e721e9d026fe4e866115_2_795x750.jpeg 1.5x, https://cdn3.ldstatic.com/original/4X/1/2/d/12d63a96e00c6a4a37c4e721e9d026fe4e866115.jpeg 2x" data-dominant-color="353536"></a></div><p></p>
<p></p><div class="lightbox-wrapper"><a class="lightbox" href="https://cdn3.ldstatic.com/original/4X/5/c/f/5cfb5845489eef4815b98836953410990e3fa31c.png" data-download-href="/uploads/short-url/dgyqIWBzTJA7mGiWukg8HuPMwVu.png?dl=1" title="image" rel="noopener nofollow ugc"><img src="https://cdn3.ldstatic.com/optimized/4X/5/c/f/5cfb5845489eef4815b98836953410990e3fa31c_2_423x500.png" alt="image" data-base62-sha1="dgyqIWBzTJA7mGiWukg8HuPMwVu" width="423" height="500" srcset="https://cdn3.ldstatic.com/optimized/4X/5/c/f/5cfb5845489eef4815b98836953410990e3fa31c_2_423x500.png, https://cdn3.ldstatic.com/optimized/4X/5/c/f/5cfb5845489eef4815b98836953410990e3fa31c_2_634x750.png 1.5x, https://cdn3.ldstatic.com/optimized/4X/5/c/f/5cfb5845489eef4815b98836953410990e3fa31c_2_846x1000.png 2x" data-dominant-color="F4F5F3"></a></div><p></p>
<p>青春版、正式版的佬都可以用的哈，把用不完的订阅快过期的订阅拿来发光发热吧~<br>
分享的同时，还能享受到别人的鸡场订阅，妙哉！<br>
有bug或者有更好的建议可以本帖提出来，我喊我的ai工人尽快修改更新迭代！</p>
<p>入口：<a href="https://ai01.teleapi.top/ipcheck/pool" class="inline-onebox" rel="noopener nofollow ugc">蹬蹬堂订阅共享池 · 虾蹬验真</a></p>
            <p><small>67 个帖子 - 63 位参与者</small></p>
            <p><a href="https://linux.do/t/topic/3185921">阅读完整话题</a></p>
          ]]></description>
          <link>https://linux.do/t/topic/3185921</link>
          <pubDate>Mon, 16 Nov 2026 09:59:23 +0000</pubDate>
          <discourse:topicPinned>No</discourse:topicPinned>
          <discourse:topicClosed>No</discourse:topicClosed>
          <discourse:topicArchived>No</discourse:topicArchived>
          <guid isPermaLink="false">linux.do-topic-3185921</guid>
          <source url="https://linux.do/t/topic/3185921.rss">蹬蹬堂 订阅共享池 公益项目上线了</source>
        </item><item>
          <title>今天继续分享，我搜集的各种免费网络搜索api</title>
          <dc:creator><![CDATA[loading1]]></dc:creator>
          <category>福利羊毛</category>
          <description><![CDATA[
            <p>前几天分享了一些低价的deepseek渠道，没想到大家有不少感兴趣的，不过格式有点问题导致大家看起来比较困难，这次我分享一些我搜集的免费（白嫖）网络搜索api，这种渠道不少，所以那种一次性的羊毛我很少收藏，一次性的其实有不少呢，今天列出来的基本都是可以循环白嫖的，甚至好多家google登录可以整多倍白嫖额度。<br>
<strong>欢迎大家补充</strong>，我最喜欢羊毛了。<br>
如果大家需要deepseek更详细的渠道，我给大家整理一份。<br>
2026.11.17 补一个，有个佬反馈的agent.tinyfish.ai搜索很好用， <strong>30 次/分钟、500 次/小时</strong>，没有月度总量池——按小时算，一天满打满算上万次</p>
<h1><a name="p-24846954-api-1" class="anchor" href="https://linux.do#p-24846954-api-1" aria-label="标题链接"></a>联网搜索 API 免费额度一览</h1>
<div class="md-table">
<table>
<thead>
<tr>
<th>平台</th>
<th>免费额度</th>
<th>定位</th>
</tr>
</thead>
<tbody>
<tr>
<td>Keenable</td>
<td>免费 10 万次/月/号（多号可叠加）；无 key 也能调，1000 次/小时/IP</td>
<td>免费主力，质量第一档</td>
</tr>
<tr>
<td>知乎开放平台</td>
<td>全网搜索、知乎搜索各 5000 次/天，两池独立</td>
<td>中文新闻实时性强；知乎搜索查经验贴</td>
</tr>
<tr>
<td>AnySearch</td>
<td>免费 1000 次/天/号</td>
<td>英文强；中文小众题有误路由风险</td>
</tr>
<tr>
<td>Linkup</td>
<td>每月自动补满 $20 ≈ 4000 次标准搜索/号</td>
<td>每月续杯型免费层</td>
</tr>
<tr>
<td>Tavily</td>
<td>免费 1000 次/月/号</td>
<td>常用搜索后端</td>
</tr>
<tr>
<td>Exa</td>
<td>每月送 $10 额度 ≈ 2500 次搜索或 1 万页抓取</td>
<td>抓取精检</td>
</tr>
<tr>
<td>百度千帆 AI 搜索</td>
<td>免费 100 次/天</td>
<td>中文补源</td>
</tr>
<tr>
<td>火山豆包搜索</td>
<td>免费 500 次/月</td>
<td>找图专用</td>
</tr>
<tr>
<td>Brave Search API</td>
<td>每月送 $5 credit ≈ 1000 次搜索（需绑卡激活）</td>
<td>独立索引，英文补充</td>
</tr>
<tr>
<td><a href="http://You.com" rel="noopener nofollow ugc">You.com</a></td>
<td>无 key 的 MCP 免费档 100 次/天（长期）</td>
<td>随用随取</td>
</tr>
<tr>
<td>open-websearch</td>
<td>完全免费、自建无 key（会限流）</td>
<td>Web 发现补充层</td>
</tr>
<tr>
<td>Serper</td>
<td>注册送 2500 次一次性</td>
<td>一次性额度</td>
</tr>
<tr>
<td>Serpex</td>
<td>免费 200 credits 一次性</td>
<td>备用</td>
</tr>
<tr>
<td>Parallel</td>
<td>绑支付方式每月送 $5（未核实到账）</td>
<td>英文补充搜索</td>
</tr>
<tr>
<td>元宝搜索（腾讯云 WSA）</td>
<td>每月 2000 次免费为限时活动（2026-11-30 结束），平时 ¥14/千次起</td>
<td>独家可搜公众号</td>
</tr>
<tr>
<td>DeepSeek 官方搜索</td>
<td>无免费，¥5/千次</td>
<td>付费留用</td>
</tr>
</tbody>
</table>
</div>
            <p><small>34 个帖子 - 25 位参与者</small></p>
            <p><a href="https://linux.do/t/topic/3186113">阅读完整话题</a></p>
          ]]></description>
          <link>https://linux.do/t/topic/3186113</link>
          <pubDate>Mon, 16 Nov 2026 10:35:06 +0000</pubDate>
          <discourse:topicPinned>No</discourse:topicPinned>
          <discourse:topicClosed>No</discourse:topicClosed>
          <discourse:topicArchived>No</discourse:topicArchived>
          <guid isPermaLink="false">linux.do-topic-3186113</guid>
          <source url="https://linux.do/t/topic/3186113.rss">今天继续分享，我搜集的各种免费网络搜索api</source>
        </item><item>
          <title>难绷，程序员真的是穷途末路了</title>
          <dc:creator><![CDATA[中国人会飞]]></dc:creator>
          <category>搞七捻三</category>
          <description><![CDATA[
            <p>两年前公司有个40多点的大牛离职了<br>
大牛之前在外企干了很多年，能力也是全公司top级别的</p>
<p>今天发现在当保安<br>
实在是有点难绷<br>
程序员的末路真的是保安吗</p>
            <p><small>110 个帖子 - 98 位参与者</small></p>
            <p><a href="https://linux.do/t/topic/3186102">阅读完整话题</a></p>
          ]]></description>
          <link>https://linux.do/t/topic/3186102</link>
          <pubDate>Mon, 16 Nov 2026 10:33:02 +0000</pubDate>
          <discourse:topicPinned>No</discourse:topicPinned>
          <discourse:topicClosed>No</discourse:topicClosed>
          <discourse:topicArchived>No</discourse:topicArchived>
          <guid isPermaLink="false">linux.do-topic-3186102</guid>
          <source url="https://linux.do/t/topic/3186102.rss">难绷，程序员真的是穷途末路了</source>
        </item>
</channel>
</rss>
`
