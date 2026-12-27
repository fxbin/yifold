import {describe,expect,it,vi} from "vitest";
import {fireEvent,render,screen} from "@testing-library/react";
import DiscoveryStopControl from "./DiscoveryStopControl";
const studyID="study_"+"a".repeat(64),planReviewDigest="sha256:"+"b".repeat(64);
describe("只通知父级的原探索停止控制",()=>{
  it("只在原请求在途显示按钮，同帧双点只委托一次原study+plan",()=>{
    const onStop=vi.fn();render(<DiscoveryStopControl studyID={studyID} planReviewDigest={planReviewDigest} pending onStop={onStop}/>);const button=screen.getByRole("button",{name:"停止后续请求"});fireEvent.click(button);fireEvent.click(button);expect(onStop).toHaveBeenCalledTimes(1);expect(onStop).toHaveBeenCalledWith(studyID,planReviewDigest);expect(screen.queryByRole("button",{name:"停止后续请求"})).toBeNull();expect(screen.getByRole("status")).toHaveTextContent("正在等待本机停止请求回执");
  });
  it("父级四态仅如实显示，不宣称已经停止/没收费，也不重发",()=>{
    const onStop=vi.fn(),props={studyID,planReviewDigest,pending:true,onStop};const {rerender}=render(<DiscoveryStopControl {...props} stopState="requesting"/>);expect(screen.getByRole("status")).toHaveTextContent("正在等待");
    rerender(<DiscoveryStopControl {...props} stopState="stop_requested"/>);expect(screen.getByRole("status")).toHaveTextContent("不保证已经发出的请求停止处理或不产生费用");
    rerender(<DiscoveryStopControl {...props} stopState="not_running"/>);expect(screen.getByRole("status")).toHaveTextContent("不表示未发送、已停止或没有费用");
    rerender(<DiscoveryStopControl {...props} pending={false} stopState="unknown"/>);expect(screen.getByRole("status")).toHaveTextContent("可能仍处理或计费");expect(screen.queryByRole("button")).toBeNull();expect(onStop).not.toHaveBeenCalled();
  });
  it("错误锚点或未在途不暴露停止；新原号独立允许父控制",()=>{
    const onStop=vi.fn(),props={studyID,planReviewDigest,pending:true,onStop};const {rerender}=render(<DiscoveryStopControl {...props} planReviewDigest="bad"/>);expect(screen.queryByRole("button")).toBeNull();rerender(<DiscoveryStopControl {...props} pending={false}/>);expect(screen.queryByRole("button")).toBeNull();
    rerender(<DiscoveryStopControl {...props}/>);fireEvent.click(screen.getByRole("button",{name:"停止后续请求"}));rerender(<DiscoveryStopControl {...props} studyID={"study_"+"c".repeat(64)}/>);fireEvent.click(screen.getByRole("button",{name:"停止后续请求"}));expect(onStop).toHaveBeenCalledTimes(2);expect(onStop).toHaveBeenLastCalledWith("study_"+"c".repeat(64),planReviewDigest);
  });
});
