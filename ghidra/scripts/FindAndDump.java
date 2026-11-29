// FindAndDump.java - find byte pattern in program memory, dump insns + decompile around each hit.
// Usage: analyzeHeadless ... -postScript FindAndDump.java <hexbytes> <outfile>
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.address.*;
import ghidra.program.model.listing.*;
import ghidra.program.model.mem.*;
import java.io.PrintWriter;

public class FindAndDump extends GhidraScript {
    public void run() throws Exception {
        String[] args = getScriptArgs();
        String hex = args[0].replace(" ", "");
        byte[] pat = new byte[hex.length()/2];
        for (int i=0;i<pat.length;i++) pat[i] = (byte)Integer.parseInt(hex.substring(2*i,2*i+2),16);
        PrintWriter w = new PrintWriter(args[1], "UTF-8");
        Memory mem = currentProgram.getMemory();
        Listing l = currentProgram.getListing();
        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);
        int hits = 0;
        // scan each initialized block
        MemoryBlock[] blocks = mem.getBlocks();
        for (MemoryBlock blk : blocks) {
            if (!blk.isInitialized() || !blk.isRead()) continue;
            byte[] buf = new byte[(int)blk.getSize()];
            try { blk.getBytes(blk.getStart(), buf); } catch (Exception e) { continue; }
            for (int i = 0; i + pat.length <= buf.length; i++) {
                boolean ok = true;
                for (int k = 0; k < pat.length; k++) if (buf[i+k] != pat[k]) { ok = false; break; }
                if (!ok) continue;
                long a = blk.getStart().getOffset() + i;
                hits++;
                if (hits > 4) continue;
                Address addr = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(a);
                w.println("# === hit at " + addr + " ===");
                // try to disassemble around: back up 8 and forward 24
                Address start = addr.subtract(8);
                try { disassemble(start); } catch (Exception e) {}
                Instruction ins = l.getInstructionAt(addr);
                if (ins == null) { try { disassemble(addr); ins = l.getInstructionAt(addr); } catch (Exception e) {} }
                for (int n = 0; ins != null && n < 22; n++, ins = ins.getNext())
                    w.println("   " + ins.getAddress() + "  " + ins.toString());
                // decompile containing function if any
                Function f = l.getFunctionContaining(addr);
                if (f == null) {
                    try { f = createFunction(addr, null); } catch (Exception e) {}
                }
                if (f != null) {
                    w.println("-- function " + f.getName() + " @ " + f.getEntryPoint());
                    DecompileResults res = decomp.decompileFunction(f, 120, monitor);
                    if (res.decompileCompleted()) w.println(res.getDecompiledFunction().getC());
                    else w.println("/* failed: " + res.getErrorMessage() + " */");
                }
            }
        }
        w.println("# total hits (cap shown): " + hits);
        w.close();
        println("WROTE " + args[1] + " hits=" + hits);
    }
}